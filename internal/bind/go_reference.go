package bind

import (
	"bytes"
	"fmt"
	"strings"
)

func (m *module) goReferences(b *bytes.Buffer) {
	b.WriteString(`
var (
	refMu sync.Mutex
	next uint64
	refs = make(map[uint64]any)
)

func retain(v any) uint64 {
	refMu.Lock()
	next++
	id := next
	refs[id] = v
	refMu.Unlock()
	return id
}

func lookup[T any](id uint64) T {
	refMu.Lock()
	v, _ := refs[id].(T)
	refMu.Unlock()
	return v
}

func drop(id uint64) any {
	refMu.Lock()
	v := refs[id]
	delete(refs, id)
	refMu.Unlock()
	return v
}
`)
	if m.hasObjects() {
		fmt.Fprintf(b, `
var errReleased = errors.New("released Go object")

//export ffi_%[1]s_object_retain
func ffi_%[1]s_object_retain(handle C.uint64_t) C.uint64_t {
	v:=lookup[any](uint64(handle))
	if v==nil {return 0}
	return C.uint64_t(retain(v))
}

//export ffi_%[1]s_object_release
func ffi_%[1]s_object_release(handle C.uint64_t) {
	drop(uint64(handle))
}
`, m.name)
	}
	if !m.hasCallbacks() {
		return
	}
	fmt.Fprintf(b, `
type callback struct {
	user C.uintptr_t
	dispatch C.%[1]sDispatch
}

//export ffi_%[1]s_alloc
func ffi_%[1]s_alloc(size C.size_t) unsafe.Pointer { return C.malloc(size) }

//export ffi_%[1]s_callback_create
func ffi_%[1]s_callback_create(user C.uintptr_t, dispatch C.%[1]sDispatch) C.uint64_t {
	c := &callback{user,dispatch}
	runtime.AddCleanup(c,func(ref callback) {
		C.invoke(ref.dispatch,ref.user,-1,nil,0,nil)
	}, *c)
	return C.uint64_t(retain(c))
}

//export ffi_%[1]s_callback_release
func ffi_%[1]s_callback_release(handle C.uint64_t) {
	drop(uint64(handle))
}

func (c *callback) call(method int, data []byte) (C.%[1]sResult, error) {
	var out C.%[1]sResult
	C.invoke(c.dispatch,c.user,C.int32_t(method),unsafe.Pointer(unsafe.SliceData(data)),C.size_t(len(data)),&out)
	runtime.KeepAlive(c)
	switch out.failed {
	case 0:
		return out,nil
	case 2:
		return out,context.Canceled
	case 3:
		return out,context.DeadlineExceeded
	default:
		message := string(unsafe.Slice((*byte)(out.data), int(out.size)))
		return out,errors.New(message)
	}
}
`, m.name)
	for _, v := range m.values {
		if !v.callback {
			continue
		}
		fmt.Fprintf(b, "type proxy%d struct { *callback }\n", v.id)
		for index, f := range v.methods {
			v.goCallback(b, index, f)
		}
	}
}

func (v *value) goCallback(b *bytes.Buffer, index int, f function) {
	var params, results, sizes []string
	for i, p := range f.params {
		params = append(params, fmt.Sprintf("a%d %s", i, p.typ.goName))
		sizes = append(sizes, fmt.Sprintf("size%d(a%d)", p.typ.id, i))
	}
	if f.result != nil {
		results = append(results, "value "+f.result.goName)
	}
	if f.hasError {
		results = append(results, "err error")
	}
	fmt.Fprintf(b, "func (p proxy%d) %s(%s) (%s) {\n", v.id, f.name, strings.Join(params, ","), strings.Join(results, ","))
	if len(sizes) != 0 {
		fmt.Fprintf(b, "data := make([]byte,0,%s)\n", strings.Join(sizes, "+"))
		for i, p := range f.params {
			fmt.Fprintf(b, "data = write%d(data,a%d)\n", p.typ.id, i)
		}
	} else {
		b.WriteString("var data []byte\n")
	}
	if f.result != nil || f.hasError {
		fmt.Fprintf(b, "out,err := p.callback.call(%d,data)\n", index)
	} else {
		fmt.Fprintf(b, "out,_ := p.callback.call(%d,data)\n", index)
	}
	b.WriteString("if out.data!=nil {defer C.free(out.data)}\n")
	if f.result != nil {
		b.WriteString("if err==nil {r:=input(unsafe.Slice((*byte)(out.data),int(out.size)))\n")
		switch {
		case f.result.object:
			fmt.Fprintf(b, "value,_=drop(binary.LittleEndian.Uint64(r.take(8))).(%s)\n", f.result.goName)
		case f.result.callback:
			fmt.Fprintf(b, "if c,ok:=drop(binary.LittleEndian.Uint64(r.take(8))).(*callback);ok{value=proxy%d{c}}\n", f.result.id)
		default:
			fmt.Fprintf(b, "value=r.read%d()\n", f.result.id)
		}
		b.WriteString("}\n")
	}
	b.WriteString("return\n}\n")
}
