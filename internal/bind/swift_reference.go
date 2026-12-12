package bind

import (
	"bytes"
	"fmt"
	"strings"
)

func (m *module) swiftObject(b *bytes.Buffer, v *value) {
	fmt.Fprintf(b, `
public final class %[1]s: Sendable {
    fileprivate let _handle: UInt64

    fileprivate init(_ handle: UInt64) {
        _handle = handle
    }

    deinit {
        ffi_%[2]s_object_release(_handle)
    }
`, v.name, m.name)
	var members []function
	setters := make(map[string]function)
	for _, f := range m.functions {
		if f.receiver != v {
			continue
		}
		if f.property != "" && f.result == nil {
			setters[f.property] = f
		} else {
			members = append(members, f)
		}
	}
	for _, f := range members {
		var body bytes.Buffer
		indent := "    "
		if f.property == "" {
			f.swiftFunction(&body, m.name)
		} else {
			fmt.Fprintf(b, "\n    public var %s: %s {\n", swiftName(f.property), f.result.swiftType())
			indent += "    "
			body.WriteString("get")
			f.swiftBody(&body, m.name, nil)
			body.WriteString("set")
			setters[f.property].swiftBody(&body, m.name, []string{"newValue"})
		}
		for line := range strings.Lines(body.String()) {
			if line != "\n" {
				b.WriteString(indent)
			}
			b.WriteString(line)
		}
		if f.property != "" {
			b.WriteString("    }\n")
		}
	}
	b.WriteString("}\n")
}

func (v *value) swiftProtocol(b *bytes.Buffer) {
	fmt.Fprintf(b, "\npublic protocol %s: Sendable {\n", v.name)
	for _, method := range v.methods {
		b.WriteString("    ")
		method.swiftSignature(b, true)
		b.WriteByte('\n')
	}
	b.WriteString("}\n")
}

func (m *module) swiftDispatch(b *bytes.Buffer) {
	fmt.Fprintf(b, `
private final class _Callback: Sendable {
    typealias Invoke = @Sendable (Int32, inout _Output, inout _Input) throws -> Void
    let invoke: Invoke

    init(_ invoke: @escaping Invoke) {
        self.invoke = invoke
    }
}

private func _dispatch(
    _ user: UInt, _ method: Int32, _ data: UnsafeMutableRawPointer?, _ size: Int,
    _ result: UnsafeMutablePointer<%[1]sResult>?
) {
    let callback = Unmanaged<_Callback>.fromOpaque(UnsafeRawPointer(bitPattern: user)!)
    guard let result else {
        callback.release()
        return
    }
    var request = _Output(bytes: UnsafeRawBufferPointer(start: data, count: size))
    var response = _Input()
    do {
        try callback.takeUnretainedValue().invoke(method, &request, &response)
    } catch {
        if error is CancellationError {
            result.pointee.failed = 2
        } else if let error = error as? %[1]sError, error.isDeadlineExceeded {
            result.pointee.failed = 3
        } else {
            result.pointee.failed = 1
        }
        response.bytes = Array(error.localizedDescription.utf8)
    }
    response.bytes.withUnsafeBytes { bytes in
        guard !bytes.isEmpty else { return }
        let data = ffi_%[1]s_alloc(bytes.count)!
        data.copyMemory(from: bytes.baseAddress!, byteCount: bytes.count)
        result.pointee.data = data
        result.pointee.size = bytes.count
    }
}
`, m.name)
}

func (v *value) swiftCallback(b *bytes.Buffer, module string) {
	b.WriteString(`        let callback = _Callback { method, request, response in
            switch method {
`)
	for i, method := range v.methods {
		fmt.Fprintf(b, "            case %d:\n                ", i)
		if method.result != nil {
			b.WriteString("let result = ")
		}
		if method.hasError {
			b.WriteString("try ")
		}
		var args []string
		for _, p := range method.params {
			args = append(args, fmt.Sprintf("request.read%d()", p.typ.id))
		}
		fmt.Fprintf(b, "value.%s(%s)\n", swiftName(method.name), strings.Join(args, ", "))
		switch {
		case method.result == nil:
		case method.result.object:
			fmt.Fprintf(b, `                let handle = result.map { object in
                    withExtendedLifetime(object) { ffi_%s_object_retain(object._handle) }
                }
                response.integer(handle ?? 0)
`, module)
		case method.result.callback:
			fmt.Fprintf(b, `                if let result {
                    response.write%d(result, transfer: true)
                } else {
                    response.integer(UInt64(0))
                }
`, method.result.id)
		default:
			b.WriteString("                ")
			if method.result.checksLength {
				b.WriteString("try ")
			}
			fmt.Fprintf(b, "response.write%d(result)\n", method.result.id)
		}
	}
	fmt.Fprintf(b, `            default: throw %[1]sError(message: "unknown callback method")
            }
        }
        let user = Unmanaged.passRetained(callback).toOpaque()
        let token = ffi_%[1]s_callback_create(UInt(bitPattern: user), _dispatch)
        if !transfer { registrations.append(token) }
        integer(token)
`, module)
}
