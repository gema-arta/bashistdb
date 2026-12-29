/*
Command bashistdb stores and retrieves bash history into/from a sqlite3
database. It provides advanced functionality such as saving remotely,
keeping history from many users, restoring, quering etc.

bashistdb
=========

Introduction
-----------

Bashistdb stands for Bash History Database.

This is a modified version of https://github.com/andmarios/bashistdb by Marios
Andreopoulos, changed in December 2026.

Bashistdb stores bash history into a sqlite database.
It can either be run as standalone, or it can be run in server-client mode,
where many clients can store their history into a single database over the
network. In this mode, communications are compressed and encrypted.

Bashistdb stores for each history line the time it was run, the user that run it
and the hostname. Currently it isn't meant to be secure against users. This means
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

-s -w leaves out what only debuggers need, 40% of the program. Do not pack it with
upx: it would take 30ms to start instead of 2ms, after each of your commands.

If you are on a hardened machine, you may need instead:

	$ go install -ldflags '-s -w -extldflags=-fno-PIC' .

A static program needs no libraries of the system, so it also runs on Alpine, on older
distributions and in empty containers. To build one from source on Linux, install musl
(musl-tools in Debian and Ubuntu) and run:

	$ make static

This makes bashistdb-static. Large imports take 10 to 20% longer with it, the rest is as
fast as usual. It finds hosts with /etc/hosts and DNS only, so names like printer.local
may not work. Updates of the system do not reach the C library inside: to get its fixes,
build again. The README has more about it.

With clang and llvm installed,

	$ make pgo

makes bashistdb-pgo. For it clang first counts what a trial run uses most, so searches of
a long history take 15 to 20% less time. The README compares it with other builds.

Bashistdb needs your history to be timestamped in order to work. It understands
the RFC3339 time format.
If you want to also import your current history, you need to add unique
timestamps to it. Bashistdb can perform these steps for you in one step:

	$ bashistdb -init

Then run source ~/.bashrc in every terminal that is open, including this one,
before you close it. Until then a terminal writes its commands without
timestamps, and bash takes them all for a part of the last command in your
history. The original history is kept as ~/.bash_history.bak-DATE.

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
the 24 last months. The original is kept as ~/.bash_history.bak-DATE.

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

### Server - Client mode ###

Start your server¹:

	$ bashistdb -server -key <PASSPHRASE>

	The server refuses to start without a passphrase: with an empty one anyone
	could read and change the stored history.

From your client machine run bashistdb in client mode:

	$ history | bashistdb -remote <SERVER> -key <PASSPHRASE>

If the server can not be reached, the client keeps your commands in
~/.bashistdb.outbox-SERVER.sqlite3 and sends them after the next import that
succeeds, usually your next command. Upgrade the server before the clients: older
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

The server logs its latest 100000 connections in its database, table connlog.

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
client leaves a mark, ~/.bashistdb.sealed-SERVER, and refuses replies without it from
that server. If you ever go back to an older version of the server, delete the mark.

1: By default the server listens on all network interfaces. `-listen ADDRESS`
keeps it to one address, for example `-listen 127.0.0.1`. The address can also
come from the BASHISTDB_LISTEN environment variable or the configuration file.

### Knobs ###

Run `bashistdb -h` to get a glimpse of available options. They are easy to understand.
Currently the most useful command not covered until here is `-g`. G stands for global
and makes your query to search for commands from all users at any host.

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
*/
package main
