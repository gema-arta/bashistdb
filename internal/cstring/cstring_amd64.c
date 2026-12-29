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

//go:build musl

// These use SSE2, which every amd64 processor has. There are no headers with
// intrinsics here, because musl-gcc does not find them.

#include <stddef.h>
#include <stdint.h>

typedef char v16 __attribute__((vector_size(16), may_alias));
typedef v16 v16u __attribute__((aligned(1)));
typedef uint64_t u64u __attribute__((aligned(1), may_alias));
typedef uint32_t u32u __attribute__((aligned(1), may_alias));

#define LOAD(from) (*(const v16u *)(from))
#define STORE(to, v) (*(v16u *)(to) = (v))
// One bit for each byte
#define BITS(v) ((unsigned)__builtin_ia32_pmovmskb128((v16)(v)))

// upto128 reads everything before it writes, so the memory may overlap. The pieces
// from the start and from the end overlap too, unless n is the largest for them.
static inline __attribute__((always_inline)) void *upto128(char *to, const char *from, size_t n) {
	if (n >= 16) {
		v16 a = LOAD(from), z = LOAD(from + n - 16);
		if (n > 32) {
			v16 b = LOAD(from + 16), y = LOAD(from + n - 32);
			if (n > 64) {
				v16 c = LOAD(from + 32), d = LOAD(from + 48);
				v16 w = LOAD(from + n - 64), x = LOAD(from + n - 48);
				STORE(to + 32, c);
				STORE(to + 48, d);
				STORE(to + n - 64, w);
				STORE(to + n - 48, x);
			}
			STORE(to + 16, b);
			STORE(to + n - 32, y);
		}
		STORE(to, a);
		STORE(to + n - 16, z);
	} else if (n >= 8) {
		uint64_t a = *(const u64u *)from, z = *(const u64u *)(from + n - 8);
		*(u64u *)to = a;
		*(u64u *)(to + n - 8) = z;
	} else if (n >= 4) {
		uint32_t a = *(const u32u *)from, z = *(const u32u *)(from + n - 4);
		*(u32u *)to = a;
		*(u32u *)(to + n - 4) = z;
	} else if (n > 0) {
		char a = from[0], m = from[n / 2], z = from[n - 1];
		to[0] = a;
		to[n / 2] = m;
		to[n - 1] = z;
	}
	return to;
}

// forward and backward copy more than 64 bytes. They read the last block they write
// first, before it may be overwritten.

static __attribute__((noinline)) void *forward(char *to, const char *from, size_t n) {
	v16 w = LOAD(from + n - 64), x = LOAD(from + n - 48);
	v16 y = LOAD(from + n - 32), z = LOAD(from + n - 16);
	char *start = to, *end = to + n;
	for (; n > 64; n -= 64, from += 64, to += 64) {
		v16 a = LOAD(from), b = LOAD(from + 16), c = LOAD(from + 32), d = LOAD(from + 48);
		STORE(to, a);
		STORE(to + 16, b);
		STORE(to + 32, c);
		STORE(to + 48, d);
	}
	STORE(end - 64, w);
	STORE(end - 48, x);
	STORE(end - 32, y);
	STORE(end - 16, z);
	return start;
}

static __attribute__((noinline)) void *backward(char *to, const char *from, size_t n) {
	v16 w = LOAD(from), x = LOAD(from + 16), y = LOAD(from + 32), z = LOAD(from + 48);
	while (n > 64) {
		n -= 64;
		v16 a = LOAD(from + n), b = LOAD(from + n + 16);
		v16 c = LOAD(from + n + 32), d = LOAD(from + n + 48);
		STORE(to + n, a);
		STORE(to + n + 16, b);
		STORE(to + n + 32, c);
		STORE(to + n + 48, d);
	}
	STORE(to, w);
	STORE(to + 16, x);
	STORE(to + 32, y);
	STORE(to + 48, z);
	return to;
}

void *memcpy(void *restrict to, const void *restrict from, size_t n) {
	return n <= 128 ? upto128(to, from, n) : forward(to, from, n);
}

void *memmove(void *to, const void *from, size_t n) {
	if (n <= 128)
		return upto128(to, from, n);
	// The difference wraps around if to is before from.
	return (uintptr_t)to - (uintptr_t)from >= n ? forward(to, from, n) : backward(to, from, n);
}

int memcmp(const void *left, const void *right, size_t n) {
	const unsigned char *l = left, *r = right;
	size_t i = 0;
	if (n >= 16) {
		for (;;) {
			unsigned differ = BITS(LOAD(l + i) == LOAD(r + i)) ^ 0xffff;
			if (differ) {
				i += __builtin_ctz(differ);
				return l[i] - r[i];
			}
			if (i == n - 16)
				return 0;
			i = i + 16 < n - 16 ? i + 16 : n - 16;
		}
	}
	for (; i < n; i++)
		if (l[i] != r[i])
			return l[i] - r[i];
	return 0;
}

size_t strcspn(const char *s, const char *stop) {
	if (!stop[0] || (stop[1] && stop[2])) { // SQLite asks for one or two bytes.
		unsigned char stops[256] = {1};
		const char *end = s;
		while (*stop)
			stops[(unsigned char)*stop++] = 1;
		while (!stops[(unsigned char)*end])
			end++;
		return end - s;
	}
	char first = stop[0], second = stop[1] ? stop[1] : stop[0];
	v16 x = first - (v16){0}, y = second - (v16){0};
	// Aligned blocks are within one page, so it is safe to read what surrounds s.
	const v16 *block = (const v16 *)((uintptr_t)s & -16);
	unsigned found = BITS((*block == x) | (*block == y) | (*block == 0)) >> ((uintptr_t)s & 15);
	if (found)
		return __builtin_ctz(found);
	do {
		block++;
		found = BITS((*block == x) | (*block == y) | (*block == 0));
	} while (!found);
	return (const char *)block + __builtin_ctz(found) - s;
}
