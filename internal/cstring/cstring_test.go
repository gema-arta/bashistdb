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

package cstring

import (
	"bytes"
	"syscall"
	"testing"
	"unsafe"
)

// beforeGuard returns memory that ends where reading and writing is not allowed.
func beforeGuard(t *testing.T) []byte {
	t.Helper()
	page := syscall.Getpagesize()
	mem, err := syscall.Mmap(-1, 0, 2*page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Munmap(mem) })
	if err := syscall.Mprotect(mem[page:], syscall.PROT_NONE); err != nil {
		t.Fatal(err)
	}
	return mem[:page]
}

func fill(b []byte) {
	for i := range b {
		b[i] = byte(i*7 + i>>8 + 1)
	}
}

func TestMemcpy(t *testing.T) {
	mem := beforeGuard(t)
	fill(mem)
	for n := 1; n <= 700; n++ {
		from := mem[len(mem)-n:]
		for shift := range 17 {
			got := make([]byte, n+shift+1)
			want := bytes.Clone(got)
			copy(want[shift:], from)
			memcpy(unsafe.Pointer(&got[shift]), unsafe.Pointer(&from[0]), n)
			if !bytes.Equal(got, want) {
				t.Fatalf("wrong copy of %d bytes to offset %d", n, shift)
			}
		}
	}
	from, to := bytes.Repeat([]byte("some"), 100), beforeGuard(t)
	for n := 1; n <= len(from); n++ {
		end := to[len(to)-n:]
		memcpy(unsafe.Pointer(&end[0]), unsafe.Pointer(&from[0]), n)
		if !bytes.Equal(end, from[:n]) {
			t.Fatalf("wrong copy of %d bytes to the end of a page", n)
		}
	}
}

func TestMemmove(t *testing.T) {
	const most = 330
	start := make([]byte, 2*most)
	fill(start)
	got, want := make([]byte, len(start)), make([]byte, len(start))
	for n := range most {
		for shift := range most {
			for _, move := range [][2]int{{0, shift}, {shift, 0}} {
				copy(got, start)
				copy(want, start)
				copy(want[move[0]:], want[move[1]:move[1]+n])
				memmove(unsafe.Pointer(&got[move[0]]), unsafe.Pointer(&got[move[1]]), n)
				if !bytes.Equal(got, want) {
					t.Fatalf("wrong move of %d bytes from offset %d to %d", n, move[1], move[0])
				}
			}
		}
	}
}

func TestMemcmp(t *testing.T) {
	sign := func(n int) int { return max(-1, min(1, n)) }
	a, b := beforeGuard(t), beforeGuard(t)
	for n := 1; n <= 150; n++ {
		x, y := a[len(a)-n:], b[len(b)-n:]
		fill(x)
		copy(y, x)
		if got := memcmp(unsafe.Pointer(&x[0]), unsafe.Pointer(&y[0]), n); got != 0 {
			t.Fatalf("memcmp of %d equal bytes = %d", n, got)
		}
		for i := range n {
			// What follows the first difference must not matter, bytes are unsigned.
			for _, pair := range [][2]byte{{1, 2}, {2, 1}, {0x7f, 0x80}, {0xff, 0}} {
				fill(x)
				copy(y, x)
				x[i], y[i] = pair[0], pair[1]
				if i+1 < n {
					x[n-1], y[n-1] = pair[1], pair[0]
				}
				got := sign(memcmp(unsafe.Pointer(&x[0]), unsafe.Pointer(&y[0]), n))
				if want := bytes.Compare(x, y); got != want {
					t.Fatalf("memcmp of %d bytes with %#x at %d = %d, want %d", n, pair, i, got, want)
				}
			}
		}
	}
}

func TestStrcspn(t *testing.T) {
	mem, stops := beforeGuard(t), beforeGuard(t)
	for _, stop := range []string{"", "x", "xX", "\xd0\xff", "xyz", "x\xd0\xff"} {
		stopC := stops[len(stops)-len(stop)-1:]
		copy(stopC, stop)
		for n := range 100 {
			for after := range 17 { // Bytes behind the string, where a match does not count
				s := mem[len(mem)-n-1-after:]
				for i := range s {
					s[i] = 'a'
				}
				s[n] = 0
				for i := range after {
					s[n+1+i] = stopC[0]
				}
				for at := range n + 1 {
					want := n
					if at < n && stop != "" {
						s[at] = stop[at%len(stop)]
						want = at
					}
					if got := strcspn(unsafe.Pointer(&s[0]), unsafe.Pointer(&stopC[0])); got != want {
						t.Fatalf("strcspn of %q with %q = %d, want %d", s[:n], stop, got, want)
					}
					if at < n {
						s[at] = 'a'
					}
				}
			}
		}
	}
}
