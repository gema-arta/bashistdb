# Most people only need `go install` or `go build`, see README.md.

# More build tags, e.g. make static TAGS=lowmem
TAGS =
# A compiler that comes with a static C library, for make static and static-glibc.
STATIC_CC = musl-gcc
static-glibc: STATIC_CC = gcc
# They leave out what loads libraries at run time even in a static program: the
# resolver and the user database of the C library, and extensions of SQLite.
STATIC_TAGS = netgo,osusergo,sqlite_omit_load_extension
# Faster functions for strings than those of musl, see internal/cstring
static: STATIC_TAGS := $(STATIC_TAGS),musl
# Which clang makes bashistdb-pgo. It has to come with its llvm-profdata.
CLANG = clang

.PHONY: build static static-glibc pgo

build:
	go build -tags '$(TAGS)' -ldflags='-s -w' -o bashistdb .

static static-glibc:
	CGO_ENABLED=1 CC='$(STATIC_CC)' go build -tags '$(STATIC_TAGS),$(TAGS)' -ldflags='-s -w -extldflags=-static' -o bashistdb-$@ .

# clang builds SQLite twice: first to count what a trial run uses, then to make this
# faster. PROFILE only tells go that the profile is another one than last time.
pgo: export CGO_ENABLED = 1
pgo: export CC = $(CLANG)
pgo:
	CGO_CFLAGS='-O2 -g -fprofile-generate' CGO_LDFLAGS=-fprofile-generate \
		LLVM_PROFILE_FILE='$(CURDIR)/bashistdb.profraw' go run -tags '$(TAGS)' tools/pgo/train.go
	"$$($(CLANG) -print-prog-name=llvm-profdata)" merge -o bashistdb.profdata bashistdb.profraw
	CGO_CFLAGS="-O2 -g '-fprofile-use=$(CURDIR)/bashistdb.profdata' -Wno-backend-plugin -DPROFILE=$$(cksum < bashistdb.profdata | tr ' ' _)" \
		go build -tags '$(TAGS)' -ldflags='-s -w' -o bashistdb-pgo .
