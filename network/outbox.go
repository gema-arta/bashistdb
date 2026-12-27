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

package network

import (
	"bufio"
	"bytes"
	"errors"
	"os"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
	"github.com/andmarios/bashistdb/result"
)

// The client keeps the commands it could not deliver in a database of its own,
// the outbox, and sends them after the next import that succeeds. Clients may
// run at the same time, one for each prompt. If two of them send the same
// commands, the server ignores the second copy.

// outboxBatch is how many commands of the outbox go in one message.
const outboxBatch = 5000

// keep stores the commands of an undelivered message in the outbox.
func keep(msg Message) error {
	outbox, err := database.NewWithPath(conf.Outbox)
	if err != nil {
		return err
	}
	defer func() { _ = outbox.Close() }()
	r := bufio.NewReader(bytes.NewReader(msg.Payload))
	_, err = outbox.AddFromBuffer(r, msg.User, msg.Hostname, msg.ShellPID, msg.Workdir, msg.ExitCode)
	return err
}

// readsExports tells whether the server that sent this reply can import all that we export.
func readsExports(reply Message) bool {
	return reply.Reads >= result.EXPORT_VERSION
}

// sendKept sends the commands of the outbox, if there are any, to the server
// that sent this reply. Older servers skip entries that they can not read and
// do not tell, so the commands wait until the server is upgraded.
func sendKept(reply Message) error {
	if _, err := os.Stat(conf.Outbox); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if !readsExports(reply) {
		conf.Log.Info.Println("Not sending commands kept from before: the server is too old to read all of them.")
		return nil
	}
	outbox, err := database.NewWithPath(conf.Outbox)
	if err != nil {
		return err
	}
	defer func() { _ = outbox.Close() }()

	for {
		n, err := outbox.HandOver(outboxBatch, func(export []byte) error {
			_, err := exchange(Message{Type: HISTORY, Payload: export, User: conf.User, Hostname: conf.Hostname})
			return err
		})
		if err != nil {
			return err
		}
		if n > 0 {
			conf.Log.Info.Printf("Sent %d commands kept from before.\n", n)
		}
		if n < outboxBatch {
			return nil
		}
	}
}

// tellAboutKept warns the user if the outbox holds commands. The prompt hides
// the errors of its imports, so nobody else would.
func tellAboutKept(olderServer bool) {
	if _, err := os.Stat(conf.Outbox); err != nil {
		return
	}
	outbox, err := database.NewWithPath(conf.Outbox)
	if err != nil {
		conf.Log.Info.Println("Could not open the outbox:", err)
		return
	}
	defer func() { _ = outbox.Close() }()
	var n int
	if err := outbox.QueryRow(`SELECT count(*) FROM history`).Scan(&n); err != nil {
		conf.Log.Info.Println("Could not read the outbox:", err)
	}
	if n > 0 {
		until := "for the next import"
		if olderServer {
			until = "until you upgrade the server, which is too old to read all of them"
		}
		conf.Log.Printf("%d commands did not reach the server yet. They wait in %s %s.", n, conf.Outbox, until)
	}
}
