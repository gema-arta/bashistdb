# Most people only need `go install` or `go build`, see README.md.

# More build tags, e.g. make static TAGS=lowmem
TAGS =
# A compiler that comes with a static C library. With gcc this is glibc.
STATIC_CC = musl-gcc
# They leave out what loads libraries at run time even in a static program: the
# resolver and the user database of the C library, and extensions of SQLite.
STATIC_TAGS = netgo,osusergo,sqlite_omit_load_extension

.PHONY: build static

build:
	go build -tags '$(TAGS)' -ldflags='-s -w' -o bashistdb .

static:
	CGO_ENABLED=1 CC='$(STATIC_CC)' go build -tags '$(STATIC_TAGS),$(TAGS)' -ldflags='-s -w -extldflags=-static' -o bashistdb-static .
