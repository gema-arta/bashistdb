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

// FirstTime takes note of a request and tells whether it is the first one with this id.
//
// Only servers need the table, so it is no part of the schema. Other versions
// of bashistdb do not mind it.
func (d Database) FirstTime(request int64) (bool, error) {
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS requests (id INTEGER PRIMARY KEY)`); err != nil {
		return false, err
	}
	res, err := d.Exec(`INSERT OR IGNORE INTO requests VALUES (?)`, request)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
