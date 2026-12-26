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

package database

import (
	"context"
	"database/sql"
	"fmt"
)

// useImportCache gives a connection a larger page cache until reset is called.
//
// Entries come by time, but the primary key sorts them by command, so an import
// touches pages all over it. Once they outgrow the cache, SQLite keeps writing
// them out and reading them back in. The memory is taken as it is needed.
func useImportCache(conn *sql.Conn) (reset func(), err error) {
	var before int
	if err := conn.QueryRowContext(context.Background(), `PRAGMA cache_size`).Scan(&before); err != nil {
		return nil, err
	}
	if before > 0 || before <= -importCache {
		return func() {}, nil // Chosen by the user, or large enough.
	}
	if err := setCacheSize(conn, -importCache); err != nil {
		return nil, err
	}
	return func() { _ = setCacheSize(conn, before) }, nil
}

// setCacheSize sets the page cache of a connection as SQLite takes it: in pages
// or, if negative, in KiB.
func setCacheSize(conn *sql.Conn, size int) error {
	_, err := conn.ExecContext(context.Background(), fmt.Sprintf(`PRAGMA cache_size = %d`, size))
	return err
}
