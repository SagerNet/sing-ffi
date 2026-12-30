// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import (
	"unsafe"

	"internal/goarch"
)

//go:linkname _cgo_environ
var _cgo_environ unsafe.Pointer

// rt0_android passes an empty environment to shared libraries.
func init() {
	if !islibrary || _cgo_environ == nil {
		return
	}
	environ := *(**unsafe.Pointer)(_cgo_environ)
	if environ == nil {
		return
	}
	for {
		entry := *(**byte)(unsafe.Pointer(environ))
		if entry == nil {
			return
		}
		envs = append(envs, gostring(entry))
		environ = (*unsafe.Pointer)(add(unsafe.Pointer(environ), goarch.PtrSize))
	}
}
