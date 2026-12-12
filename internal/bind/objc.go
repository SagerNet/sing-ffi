package bind

import (
	"bytes"
	"fmt"
)

func (m *module) objcBlocks() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `
#ifdef __OBJC__
#if __has_feature(objc_arc) && __has_feature(blocks)
typedef void (^%[1]sReply)(int32_t status, const void *data, size_t size);

static inline void ffi_%[1]s_reply(uintptr_t user, %[1]sResult result) {
    @autoreleasepool {
        %[1]sReply reply = (__bridge_transfer %[1]sReply)(void *)user;
        reply(result.failed, result.data, result.size);
        ffi_%[1]s_free(result.data);
    }
}
`, m.name)
	for _, f := range m.functions {
		if !f.async {
			continue
		}
		params, args := "", "NULL, 0"
		if len(f.params) > 0 || f.receiver != nil {
			params, args = "const void *data, size_t size, ", "(void *)data, size"
		}
		fmt.Fprintf(&b, `
static inline uint64_t ffi_%[1]s_start_%[2]s(%[3]s%[1]sReply reply) {
    uint64_t handle = ffi_%[1]s_context_create();
    ffi_%[1]s_%[2]s(handle, %[4]s, (uintptr_t)(__bridge_retained void *)reply, ffi_%[1]s_reply);
    return handle;
}
`, m.name, f.symbol(), params, args)
	}
	b.WriteString("#endif\n#endif\n")
	return b.Bytes()
}
