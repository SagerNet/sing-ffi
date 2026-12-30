// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package cgo

import _ "unsafe"

//go:cgo_import_static environ
//go:linkname libc_environ environ
//go:linkname _cgo_environ runtime._cgo_environ
var libc_environ byte
var _cgo_environ = &libc_environ
