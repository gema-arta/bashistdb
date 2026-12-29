bashistdb
=========

This is a modified version of [bashistdb](https://github.com/andmarios/bashistdb) by
Marios Andreopoulos, changed in December 2026. `git log 44c10af..` lists the changes.

Introduction
-----------

Bashistdb stands for Bash History Database.

Bashistdb stores bash history into a sqlite database.
It can either be run as standalone, or it can be run in server-client mode,
where many clients can store their history into a single database over the
network. In this mode, communications are compressed and encrypted.

Bashistdb stores for each history line the time it was run, the user that run it,
the hostname, the shell session PID, and the working directory. Currently it isn't
meant to be secure against users. This means
that any user may be able to see commands that other users run, or store commands
under different user and hostnames. This is by design. One person may have many
accounts in one or more machines.

It is work in progress. Some features are missing but it has a strong
foundation upon which new features can be build.

Running
-------

### Pre-requisites ###

Install bashistdb (you need Go and a C compiler, SQLite is built in):

    $ git clone https://github.com/gema-arta/bashistdb.git
    $ cd bashistdb
    $ go install -ldflags='-s -w' .

To build from source with version information from git tags:

    $ go generate ./...
    $ go build -ldflags='-s -w'

`-s -w` leaves out what only debuggers need, 40% of the program. Do not pack it with
`upx`: it would take 30ms to start instead of 2ms, after each of your commands.

If you are on a hardened machine, you may need instead:

    $ go install -ldflags '-s -w -extldflags=-fno-PIC' .

A static program needs no libraries of the system, so it also runs on Alpine, on older
distributions and in empty containers. See [Static build](#static-build).

Bashistdb needs your history to be timestamped in order to work. It understands
the RFC3339 time format.
If you want to also import your current history, you need to add unique
timestamps to it. Bashistdb can perform these steps for you in one step:

    $ bashistdb -init

Then run `source ~/.bashrc` in every terminal that is open, including this one,
before you close it. Until then a terminal writes its commands without
timestamps, and bash takes them all for a part of the last command in your
history. The original history is kept as `~/.bash_history.bak-DATE`.

#### Initializing manually ####

If you don't like the automatic setup above, you can perform the steps
needed manually.

In order to set up your bash to log and report RFC3339 timestamps, run:

    $ export HISTTIMEFORMAT="%FT%T%z "
    $ echo 'export HISTTIMEFORMAT="%FT%T%z "' >> ~/.bashrc

Add to your ~/.bashrc (safe to source multiple times):

    if [[ "$PROMPT_COMMAND" != *"bashistdb"* ]]; then
        [ -n "${PROMPT_COMMAND}" ] && PROMPT_COMMAND=$'\n'"${PROMPT_COMMAND}"
        export PROMPT_COMMAND='BASHISTDB_RC=$? BASHISTDB_CMD=$(history 1)
    [[ $BASHISTDB_CMD == "${BASHISTDB_SENT-}" ]] || (printf "%s\n" "$BASHISTDB_CMD" | BASHISTDB_PID=${BASHISTDB_SENT+$$} BASHISTDB_EXIT=${BASHISTDB_SENT+$BASHISTDB_RC} BASHISTDB_CWD=${BASHISTDB_LASTDIR-} bashistdb 2>/dev/null &)
    BASHISTDB_SENT=$BASHISTDB_CMD BASHISTDB_LASTDIR=$PWD
    [[ $BASHISTDB_RC == 0 ]] || (exit $BASHISTDB_RC) && :'"${PROMPT_COMMAND}"
    fi

Add distinct timestamps to your current bash_history, in the folder of the source:

    $ go install ./tools/addTimestamp2Hist
    $ addTimestamp2Hist -since 24 -write

This will create timestamps for your current commands that span equally accross
the 24 last months. The original is kept as `~/.bash_history.bak-DATE`.

### Upgrading ###

A new version may need to change the database. It does so the first time it opens
it, after which older versions refuse to open that database. If you run a server,
stop it before you upgrade. Version 3.0 and older let other users of the machine read
the database if your umask does. The upgrade from these takes their access away; if you
share the database on purpose, give it back with `chmod`.

### Local mode ###

In local mode your history is stored on your computer.

If several computers share the folder of the database, e.g. over NFS, bashistdb uses a
slower way to write that does not damage it as long as the file locks of that folder
work. They do not always, and between Windows and WSL a command may get lost if both
write at the same moment. Server - client mode is the safer way to share a history.

Import your current history, in a terminal that you opened after `bashistdb -init`:
older ones do not know when their commands ran. You can import it as many times as you
want. It is very fast and only new lines will be added.

    $ history | bashistdb

Check some stats:

    $ bashistdb -v 1

Perform a query; upper and lower case letters are the same:

    $ bashistdb <SEARCH TERM>

See when your last commands ran and how they ended. On a terminal the time is yellow and
commands with an exit code other than 0 are red:

    $ bashistdb -lastk 2 -f recent
    cd ~                                               # rtime@ 2026-01-10 12:00:00 exit 0 ✅
    ls missing                                         # rtime@ 2026-01-10 12:00:05 exit 2 ❌

The exit code comes from the prompt. It is not known for commands that you import with
`history` or that ran before bashistdb recorded it.

Restore your history file, percent sign (%) acts as wildcard for the query:

    $ bashistdb -format restore % > ~/.bash_history

Copy the history of all users and hosts to another database:

    $ bashistdb -g -format export % | bashistdb -db other.sqlite3

Each entry takes one line. If the exit code is known, a command spans several lines or
a name has spaces in it, the line starts with `%` and its fields are percent-encoded.
Older versions of bashistdb skip such lines.

### Deleting commands ###

Queries show the row id of each command. Use it to delete the command:

    $ bashistdb <SEARCH TERM>
    $ bashistdb -del 12,20-25

This also wipes the command from the database file. Older versions of bashistdb left
the text of deleted commands in there; `sqlite3 ~/.bashistdb.sqlite3 VACUUM` removes it,
but may give your commands new row ids. The command is still in your `~/.bash_history`.
If you import that again, the command comes back.

It is easier to keep a command out from the start: if HISTCONTROL is `ignorespace` or
`ignoreboth`, as it is on many systems, bash forgets commands that start with a space,
and bashistdb never sees them.

### Server - Client mode ###

Start your server¹:

    $ bashistdb -server -key <PASSPHRASE>

The server refuses to start without a passphrase: with an empty one anyone
could read and change the stored history.

From your client machine run bashistdb in client mode:

    $ history | bashistdb -remote <SERVER> -key <PASSPHRASE>

If the server can not be reached, the client keeps your commands in
`~/.bashistdb.outbox-SERVER.sqlite3` and sends them after the next import that
succeeds, usually your next command. Your prompt does not show such errors, but queries
tell you if commands are waiting. Upgrade the server before the clients: older
servers can not read some of the commands sent this way, so they wait until you do.

You may use a configuration file or environment variables to setup bashistdb.

Environment variables:

    $ export BASHISTDB_REMOTE=<SERVER>
    $ export BASHISTDB_KEY=<PASSPHRASE>
    $ bashistdb -verbose 1

Configuration file (~/.bashistdb.conf) is better. You can create it and update
it with bashistdb:

    $ bashistdb -r <SERVER> -k <PASSPHRASE> -p <PORT> -save

Update a variable in the configuration:

    $ bashistdb -k <NEW PASSPHRASE> -save

The server logs its latest 100000 connections in its database, table `connlog`.

Messages are encrypted using NaCl secret-key authenticated encryption and
scrypt key derivation. Check <https://github.com/andmarios/crypto/nacl/saltsecret>
if you are interested for a higher lever wrapper for golang's crypto/nacl/secretbox.
Each request brings along a random key for its reply, so that the slow key derivation
is only needed once.

Those who can listen to your network can not read a request, but they could record it
and send it again. So the server takes each request once; it remembers those that change
the history in its database, about 14MB for a million of them. It knows nothing of
requests from before it had this protection, or from another server with the same
passphrase, and can not tell if somebody held back a request to deliver it later. Set a new
passphrase after you upgrade the server, and use one passphrase for each server.

Older servers have no such protection for their replies. Once a server has it, the
client leaves a mark, `~/.bashistdb.sealed-SERVER`, and refuses replies without it from
that server. If you ever go back to an older version of the server, delete the mark.

1: By default the server listens on all network interfaces. `-listen ADDRESS`
keeps it to one address, for example `-listen 127.0.0.1`. The address can also
come from the BASHISTDB_LISTEN environment variable or the configuration file.

### Session and Working Directory Tracking ###

Bashistdb tracks which shell session (by PID) and working directory each command
was run from, and its exit code. This is done via environment variables set in the
PROMPT_COMMAND (handled automatically by `bashistdb -init`). A new terminal also sends the
last command of your history file, in case the terminal where it ran was closed before it
ended; where that was and how it ended is not known. `-init` leaves a `~/.bashrc` alone
that has these lines already; to update them, e.g. for the exit codes, remove them and run
it again.

You can filter queries by session or working directory:

    $ bashistdb -session 12345 -lastk 20
    $ bashistdb -workdir myproject -lastk 20
    $ bashistdb -session 12345 -workdir src git

These filters combine with any query type (`-lastk`, `-topk`, `-A`/`-B`/`-C`, etc.).

Use `-f all` or `-f json` to see session PID and working directory in the output.

### Knobs ###

Run `bashistdb -h` to get a glimpse of available options. They are easy to understand.
Currently the most useful command not covered until here is `-g`. G stands for global
and makes your query to search for commands from all users at any host.

An important knob is the `lowmem` build tag. Bashistdb uses scrypt to generate a new
key for each new network message. Whilst secure, it can make bashistdb in server mode
use much RAM. Scrypt's protection model is to use much RAM and CPU so that an attacker
won't be able to bruteforce your password. A light use bashistdb thus will use about 80MiB
of RAM. The server works on up to four messages at a time, so when many of them overlap it
may use about 300MiB.

You can use the lowmem build tag (`go install -tags lowmem .`)
to get a version of bashistdb that works on one message at a time and frees memory
agressively, thus usually staying below 20MiB of RAM and occasionally rising shortly to
about 45. Large imports need more in both versions. Performance wise this is sub-optimal but
if you are on a low-end server it is necessary.

### Static build ###

The usual program needs the C library of the system: glibc, in a version that is not much
older than where it was built. A static program has all it needs inside and runs on any
Linux with the same kind of processor. To build one from source, install musl
(`musl-tools` in Debian and Ubuntu) and run:

    $ make static                  # makes ./bashistdb-static
    $ make static TAGS=lowmem      # the lowmem version
    $ make static-glibc            # makes ./bashistdb-static-glibc

The latter has glibc inside instead of musl and needs no musl. All of them are about as fast
as the usual program, but with glibc the program is larger. These are the numbers of one
x86-64 computer:

|                                   | usual | static, musl | static, glibc |
|-----------------------------------|------:|-------------:|--------------:|
| Size of the program               | 6.4MB |        6.4MB |         7.2MB |
| Storing a command from the prompt | 2.6ms |        2.4ms |         2.4ms |
| Searching 200,000 commands        |  34ms |         30ms |          31ms |
| Importing 200,000 commands        | 1.38s |        1.37s |         1.35s |
| Memory for this import            |  58MB |         51MB |          57MB |

A static program has some limits:

- It is for Linux only. CI runs the tests with musl, but does not build it. We use it on
  x86-64. For other processors see below.
- It finds hosts with `/etc/hosts` and DNS only. Names that the system knows from
  elsewhere, like `printer.local`, may not work with `-r`. Use the address instead.
- Updates of the system do not reach the C library inside. To get its fixes, build again.
- It can not load extensions of SQLite. Bashistdb does not use any.

For another processor tell Go which one and use a compiler for it, for example
`gcc-aarch64-linux-gnu` in Debian and Ubuntu:

    $ GOARCH=arm64 make static-glibc STATIC_CC=aarch64-linux-gnu-gcc

We tried arm64, arm, 386, riscv64, ppc64le and s390x with clang 22 and glibc, and arm64 with
musl. All tests of the database pass and the output is the same as on x86-64. But this was
in an emulator (QEMU), so we can not tell how fast they are.

The functions for strings of musl, like `strcspn` and `memcmp`, are simple and slow. So on
x86-64 `make static` and the Docker image replace four of them with those in
`internal/cstring`, which use SSE2. Without them searches took 20% longer and large imports
10%. There are none for other processors, so `make static-glibc` may be the faster one there.

We tried other C libraries too, but none is a better choice:

- uClibc-ng is slower than musl in searches, and Debian has no package of it.
- dietlibc lacks what SQLite needs, so it does not compile.
- LLVM libc is not complete yet. It can replace the slow parts of musl
  (`CGO_LDFLAGS='-L/usr/lib/llvm-22/lib -lllvmlibc' make static` with `libllvmlibc-22-dev` of
  Debian), but on x86-64 this is not faster than `make static` alone.
- mimalloc instead of the `malloc` of glibc saves about 4% in searches, but each start takes
  about 0.5ms longer, and there is one for each command at the prompt.

### Build with clang ###

Bashistdb spends most of its time in SQLite, which is written in C. Usually gcc compiles
it. Clang can make it faster if it knows which parts matter: `make pgo` builds SQLite,
lets it work with a made-up history, and builds it again with what it learned. Install
clang with its tools (`clang` and `llvm` in Debian and Ubuntu) and run:

    $ make pgo                     # makes ./bashistdb-pgo
    $ make pgo TAGS=lowmem         # the lowmem version
    $ make pgo CLANG=clang-22      # with another version of clang

This takes about a minute and leaves the profile in `bashistdb.profraw` and
`bashistdb.profdata`.

You will notice it in searches of a long history, not at the prompt. Other flags alone, set
with `CC=clang CGO_CFLAGS=-O3 make`, change less. These are the numbers of one x86-64
computer with clang 22 and 200,000 commands; clang 19 is about as fast:

|                                   | gcc -O2, usual | clang -Os | clang -O2 | clang -O3 | make pgo |
|-----------------------------------|---------------:|----------:|----------:|----------:|---------:|
| Size of the program               |          6.4MB |     6.1MB |     6.5MB |     6.7MB |    6.4MB |
| Storing a command from the prompt |          2.7ms |     2.8ms |     2.8ms |     2.8ms |    2.7ms |
| Searching                         |           36ms |      36ms |      33ms |      32ms |     29ms |
| The 20 most used commands         |           79ms |      81ms |      75ms |      77ms |     66ms |
| Importing, processor time         |          1.13s |     1.23s |     1.16s |     1.13s |    1.05s |

`-march=native` and ThinLTO were not faster than `-O3`. Without optimization (`-O0`) searches
take more than twice as long. The lowmem version is as fast as the standard one here.

Clang makes static programs too, about as fast as those of gcc. With glibc inside use
`make static-glibc STATIC_CC=clang`. After `make pgo` its profile helps here as well, and
this was the fastest static program:

    $ CGO_CFLAGS="-O2 -fprofile-use=$PWD/bashistdb.profdata -Wno-backend-plugin" \
        make static-glibc STATIC_CC=clang

For musl, clang needs a wrapper like `musl-gcc`. The sources of musl have one, `musl-clang`,
but Debian and Ubuntu do not package it. If you have it, use
`make static STATIC_CC=musl-clang`. With the profile this was just as fast.

Clang can also look for errors in the use of memory and for undefined behavior in C. With
clang 19 and 22 all tests pass and there are no reports:

    $ CC=clang go test -asan ./...    # invalid access and leaks
    $ CC=clang go test -msan ./...    # use of uninitialized memory
    $ CC=clang CGO_CFLAGS=-fsanitize=undefined CGO_LDFLAGS=-fsanitize=undefined \
        go test -ldflags=-linkmode=external ./...

This is also true for the lowmem version. Valgrind found no lost memory either when
importing, searching and deleting. We tried all this on Linux with x86-64, and CI does none
of it.

CI/CD
-----

CI runs automatically on every push to `master` and on pull requests. It checks formatting,
runs `go vet`, `golangci-lint`, `govulncheck`, and builds both standard and lowmem variants.
The tests run with the race detector on Linux, macOS and Windows, for both variants.
The Mac has an arm64 processor, the others x86-64. One more job tests the standard variant
with musl, in the image that the Dockerfile builds with. Only there `internal/cstring` is in
use.

The tests on macOS are a workflow of their own, because GitHub has few Macs to offer at the
moment. If its job gets none within 15 minutes, it is cancelled. This does not fail CI, but
the commit still gets a red mark. Nothing was tested then, so run it again later.

Tagged releases (`v*`) have to pass all these tests first, those on macOS too. They produce
cross-platform binaries for Linux (amd64, arm64), macOS (amd64, arm64), and Windows (amd64) —
each in standard and lowmem variants.
Binaries are published as GitHub Release assets.

### Docker ###

A Docker image is published to GHCR on each tagged release:

    $ docker pull ghcr.io/gema-arta/bashistdb:latest

Run the server with a persistent volume:

    $ docker run -d \
        -p 25625:25625 \
        -v bashistdb-data:/data \
        -e BASHISTDB_KEY=your_passphrase \
        ghcr.io/gema-arta/bashistdb:latest

The image runs in server mode by default, uses `/data` as the database directory,
and exposes port `25625`. It runs as user 65532; if you mount a directory of the host at
`/data`, that user needs write access to it.

License
-------

Copyright (c) 2015-2026, Marios Andreopoulos.

This file is part of bashistdb.

Bashistdb is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

Bashistdb is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU General Public License for more details.

You should have received a copy of the GNU General Public License
along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.
