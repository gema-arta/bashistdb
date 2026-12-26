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
	"sync"

	conf "github.com/andmarios/bashistdb/configuration"
)

// Those who listen to the network can not read a request, but they can record it
// and send it again. A deletion would then hit the commands that got the row ids
// of the deleted ones, and an import would bring deleted commands back. So the
// server takes each request once.
//
// Requests have an id without knowing: the nonce they are encrypted with, which
// is random and can not be changed without the passphrase. This way it works for
// clients of any version, and their clocks do not matter.

// queries holds the ids of the queries since the server started. They change
// nothing, so it takes many of them to do harm, and they should not wait for
// others to finish writing to the database.
var queries = struct {
	sync.Mutex
	seen map[int64]struct{}
}{seen: make(map[int64]struct{})}

// firstTime tells whether a request is here for the first time. Those that change
// the history are remembered in the database, for good.
func firstTime(m Message) (bool, error) {
	if m.Type != QUERY || m.QParams.Type == conf.DELETE {
		return db.FirstTime(m.id)
	}
	queries.Lock()
	defer queries.Unlock()
	if _, ok := queries.seen[m.id]; ok {
		return false, nil
	}
	queries.seen[m.id] = struct{}{}
	return true, nil
}
