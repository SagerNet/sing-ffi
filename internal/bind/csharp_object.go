package bind

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/sagernet/sing/common"
)

const csharpHandles = `    internal sealed class _ObjectHandle : SafeHandle
    {
        internal _ObjectHandle(ulong id) : base(0, true) => SetHandle((nint)id);
        public override bool IsInvalid => handle == 0;

        protected override bool ReleaseHandle()
        {
            _Native.ReleaseObject((ulong)handle);
            return true;
        }
    }

    internal readonly ref struct _Lease
    {
        private readonly _ObjectHandle? owner;
        internal ulong Id => owner is null ? 0 : (ulong)owner.DangerousGetHandle();

        internal _Lease(_ObjectHandle? owner)
        {
            this.owner = owner;
            bool added = false;
            owner?.DangerousAddRef(ref added);
        }

        public void Dispose() => owner?.DangerousRelease();
    }

`

func (m *module) csharpObject(b *bytes.Buffer, v *value) {
	methods := common.Filter(m.functions, func(f function) bool { return f.receiver == v })
	dispose := "public void Dispose"
	setters := make(map[string]function)
	for _, f := range methods {
		if f.name == "Dispose" || f.property == "Dispose" {
			dispose = "void IDisposable.Dispose"
		}
		if f.property != "" && f.result == nil {
			setters[f.property] = f
		}
	}
	fmt.Fprintf(b, `
public sealed unsafe class %[1]s : IDisposable
{
    private _ObjectHandle? owner;
    internal %[1]s(ulong id) => owner = new(id);
    internal _ObjectHandle _Handle => Volatile.Read(ref owner) ?? throw new ObjectDisposedException(nameof(%[1]s));
    %[2]s() => Interlocked.Exchange(ref owner, null)?.Dispose();
`, v.name, dispose)
	for _, f := range methods {
		if f.property == "" || f.property == v.name {
			f.csharpFunction(b)
		} else if f.result != nil {
			fmt.Fprintf(b, "\n    public %s %s\n    {\n", f.csharpResult(), f.property)
			f.csharpAccessor(b)
			setters[f.property].csharpAccessor(b)
			b.WriteString("    }\n")
		}
	}
	b.WriteString("}\n")
}

func (f function) csharpAccessor(b *bytes.Buffer) {
	accessor := "get"
	if f.result == nil {
		accessor = "set"
	}
	fmt.Fprintf(b, "        %s\n        {\n", accessor)
	var body bytes.Buffer
	f.csharpBody(&body, []string{"value"})
	for line := range strings.Lines(body.String()) {
		b.WriteString("    ")
		b.WriteString(line)
	}
	b.WriteString("        }\n")
}

const csharpCallbacks = `    internal readonly ref struct _Registration
    {
        internal readonly ulong Id;

        internal _Registration(object target, delegate* unmanaged[Cdecl]<nint, int, byte*, nuint, _Native.Result*, void> dispatch)
        {
            ArgumentNullException.ThrowIfNull(target);
            var handle = GCHandle.Alloc(target);
            try
            {
                Id = _Native.CreateCallback(GCHandle.ToIntPtr(handle), dispatch);
            }
            catch
            {
                handle.Free();
                throw;
            }
        }

        public void Dispose() => _Native.ReleaseCallback(Id);
    }

    private static _Native.Result Reply(ReadOnlySpan<byte> bytes, int status = 0)
    {
        byte* data = bytes.IsEmpty ? null : _Native.Allocate((nuint)bytes.Length);
        bytes.CopyTo(new Span<byte>(data, bytes.Length));
        return new(data, (nuint)bytes.Length, status);
    }

    private static _Native.Result Transfer(ulong id) => Reply(new ReadOnlySpan<byte>(&id, sizeof(ulong)));

    private static _Native.Result Failure(Exception error)
    {
        int status = error switch { OperationCanceledException => 2, TimeoutException => 3, _ => 1 };
        try
        {
            return Reply(Encoding.UTF8.GetBytes(error.Message), status);
        }
        catch
        {
            return new(null, 0, status);
        }
    }

`

func (v *value) csharpDispatch(b *bytes.Buffer) {
	fmt.Fprintf(b, `    [UnmanagedCallersOnly(CallConvs = [typeof(CallConvCdecl)])]
    internal static void _Dispatch%d(nint user, int method, byte* data, nuint size, _Native.Result* result)
    {
        var handle = GCHandle.FromIntPtr(user);
        if (method == -1)
        {
            handle.Free();
            return;
        }
        try
        {
            var target = (%s)handle.Target!;
            var input = new _Output(new(data, size));
            switch (method)
            {
`, v.id, v.csharpType())
	for i, method := range v.methods {
		args := common.Map(method.params, func(p field) string { return fmt.Sprintf("input.Read%d()", p.typ.id) })
		call := fmt.Sprintf("target.%s(%s)", method.name, strings.Join(args, ", "))
		fmt.Fprintf(b, "                case %d:\n", i)
		switch {
		case method.result == nil:
			fmt.Fprintf(b, "                    %s;\n                    return;\n", call)
		case method.result.object:
			fmt.Fprintf(b, `                {
                    using var lease = new _Lease(%s?._Handle);
                    *result = Transfer(lease.Id == 0 ? 0 : _Native.RetainObject(lease.Id));
                    return;
                }
`, call)
		case method.result.callback:
			fmt.Fprintf(b, `                {
                    var value = %s;
                    *result = Transfer(value is null ? 0 : new _Registration(value, &_Dispatch%d).Id);
                    return;
                }
`, call, method.result.id)
		default:
			fmt.Fprintf(b, `                {
                    var output = new _Input();
                    output.Write%d(%s);
                    *result = Reply(output.Bytes);
                    return;
                }
`, method.result.id, call)
		}
	}
	b.WriteString(`                default: throw new ArgumentOutOfRangeException(nameof(method));
            }
        }
        catch (Exception error)
        {
            *result = Failure(error);
        }
    }

`)
}
