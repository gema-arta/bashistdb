// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
//      Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
//      Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
//      You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

//go:build musl && amd64

// Package cstring replaces the functions for strings of the C library that SQLite
// uses most. Those of musl go byte by byte. It is enough to import the package.
package cstring

// #include <string.h>
import "C"

import "unsafe"

// The tests need these, because they can not use cgo themselves.

func memcpy(to, from unsafe.Pointer, n int)  { C.memcpy(to, from, C.size_t(n)) }
func memmove(to, from unsafe.Pointer, n int) { C.memmove(to, from, C.size_t(n)) }
func memcmp(a, b unsafe.Pointer, n int) int  { return int(C.memcmp(a, b, C.size_t(n))) }

func strcspn(s, stop unsafe.Pointer) int {
	return int(C.strcspn((*C.char)(s), (*C.char)(stop)))
}
