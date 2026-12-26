// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
// 	Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// 	Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// 	You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

/*
Package database handles a SQLite3 database and access methods for the
specific needs of bashistdb.
*/
package database

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/fuzzy"
	"github.com/andmarios/bashistdb/result"
)

// historyColumns are the columns scanEntry expects.
const historyColumns = "rowid, user, host, command, datetime, shellpid, workdir, utcoffset"

// An entry is a row of the history table.
type entry struct {
	row                                    int
	user, host, command, shellpid, workdir string
	t                                      time.Time // In the time zone the command ran.
}

// scanEntry reads the current row of a query for historyColumns.
func scanEntry(rows *sql.Rows) (entry, error) {
	var e entry
	var offset int
	if err := rows.Scan(&e.row, &e.user, &e.host, &e.command, &e.t, &e.shellpid, &e.workdir, &offset); err != nil {
		return entry{}, err
	}
	if offset != 0 {
		e.t = e.t.In(time.FixedZone("", offset))
	}
	return e, nil
}

// addTo adds the entry to a result.
func (e entry) addTo(res *result.Result) {
	res.AddRow(e.row, e.user, e.host, e.command, e.shellpid, e.workdir, e.t)
}

// sessionWorkdirFilter returns SQL clause fragments and args for session/workdir filtering.
func sessionWorkdirFilter(qp conf.QueryParams) (clause string, args []interface{}) {
	if qp.Session != "" {
		clause += " AND shellpid = ?"
		args = append(args, qp.Session)
	}
	if qp.Workdir != "" {
		clause += ` AND workdir LIKE ? ESCAPE '\'`
		args = append(args, qp.Workdir)
	}
	return
}

// TopK returns the k most frequent command lines in history
func (d Database) TopK(qp conf.QueryParams) ([]byte, error) {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host, qp.Command}, filterArgs...)
	args = append(args, qp.Kappa)
	rows, err := d.Query(`SELECT command, count(*) as count FROM history
                               WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause+`
                               GROUP BY command ORDER BY count DESC LIMIT ?`,
		args...)
	if err != nil {
		return []byte{}, err
	}
	defer func() { _ = rows.Close() }()

	res := result.New("")
	for rows.Next() {
		var command string
		var count int
		if err := rows.Scan(&command, &count); err != nil {
			return []byte{}, fmt.Errorf("scan error in TopK: %w", err)
		}
		res.AddCountRow(count, command)
	}
	if err := rows.Err(); err != nil {
		return []byte{}, fmt.Errorf("rows iteration error in TopK: %w", err)
	}
	return res.Formatted(), nil
}

// LastK returns the k most recent command lines in history
func (d Database) LastK(qp conf.QueryParams) ([]byte, error) {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	baseArgs := append([]interface{}{qp.User, qp.Host, qp.Command}, filterArgs...)
	args := append(baseArgs, qp.Kappa)

	var rows *sql.Rows
	var err error
	switch qp.Unique {
	case true:
		// SQLite takes bare columns from the row holding MAX(), so each
		// command is represented by its most recent execution.
		rows, err = d.Query(`SELECT `+historyColumns+` FROM
                                      (SELECT `+historyColumns+` FROM history
                                         WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause+`
                                         GROUP BY command HAVING datetime = MAX(datetime)
                                         ORDER BY datetime DESC, rowid DESC LIMIT ?)
                                      ORDER BY datetime ASC, rowid ASC`,
			args...)
	default:
		// Timestamps have a second resolution; rowid keeps commands run
		// within a second in execution order.
		rows, err = d.Query(`SELECT `+historyColumns+` FROM
                                      (SELECT `+historyColumns+` FROM history
                                         WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause+`
                                         ORDER BY datetime DESC, rowid DESC LIMIT ?)
                                   ORDER BY datetime ASC, rowid ASC`,
			args...)
	}
	if err != nil {
		return []byte{}, err
	}
	defer func() { _ = rows.Close() }()

	res := result.New(qp.Format)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return []byte{}, fmt.Errorf("scan error in LastK: %w", err)
		}
		e.addTo(res)
	}
	if err := rows.Err(); err != nil {
		return []byte{}, fmt.Errorf("rows iteration error in LastK: %w", err)
	}
	return res.Formatted(), nil
}

// DefaultQuery returns history within the search criteria in the format requested
func (d Database) DefaultQuery(qp conf.QueryParams) ([]byte, error) {
	// SQLite's regexp extension is problematic; most systems don't have it, loading
	// it is extremely error prone (almost impossible to get right), even we manage
	// to load it, it doesn't seem to work with our queries. Thus I use go's regexp
	// library. This makes bashistdb slower when in regexp mode since it has to process
	// all the history entries itself. Also it makes difficult to add pcre support
	// to anything but the DefaultQuery
	var regex *regexp.Regexp
	var err error
	commandQuery := `AND command LIKE ? ESCAPE '\'` // This is used for normal searches. Fast.
	if qp.Regex {
		regex, err = regexp.Compile(qp.Command)
		if err != nil {
			return []byte{}, err
		}
		commandQuery = "" // For regex we filter in Go, so we fetch matching user/host rows.
	}

	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := []interface{}{qp.User, qp.Host}
	if !qp.Regex {
		args = append(args, qp.Command)
	}
	args = append(args, filterArgs...)

	var rows *sql.Rows
	switch qp.Unique {
	case true:
		// Each command by its most recent execution (SQLite's MAX() rule, see LastK).
		rows, err = d.Query(`SELECT `+historyColumns+` FROM history
                                        WHERE user LIKE ? AND host LIKE ? `+commandQuery+filterClause+`
                                        GROUP BY command HAVING datetime = MAX(datetime) ORDER BY datetime ASC, rowid ASC`,
			args...)
	default:
		rows, err = d.Query(`SELECT `+historyColumns+` FROM history
                                         WHERE user LIKE ? AND host LIKE ? `+commandQuery+filterClause+`
                                         ORDER BY datetime ASC, rowid ASC`,
			args...)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	res := result.New(qp.Format)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("scan error in DefaultQuery: %w", err)
		}
		switch qp.Regex {
		case true:
			if regex.MatchString(e.command) {
				e.addTo(res)
			}
		default:
			e.addTo(res)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error in DefaultQuery: %w", err)
	}
	// Return the result without the newline at the end.
	return res.Formatted(), nil
}

// RunQuery is a wrapper around various queries.
func (d Database) RunQuery(p conf.QueryParams) ([]byte, error) {
	switch p.Type {
	case conf.QUERY:
		return d.DefaultQuery(p)
	case conf.QUERY_LASTK:
		return d.LastK(p)
	case conf.QUERY_TOPK:
		return d.TopK(p)
	case conf.QUERY_USERS:
		return d.Users(p)
	case conf.QUERY_DEMO:
		return d.Demo(p)
	case conf.QUERY_ROW:
		return d.ReturnRow(p)
	case conf.DELETE:
		return d.DeleteRows(p)
	case conf.QUERY_CONTENT:
		return d.ContentQuery(p)
	case conf.QUERY_FUZZY:
		return d.FuzzyQuery(p)
	}

	return []byte{}, errors.New("unknown query type")
}

// Users returns unique user@host pairs from the database.
func (d Database) Users(qp conf.QueryParams) (res []byte, e error) {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host, qp.Command}, filterArgs...)
	var result bytes.Buffer
	result.WriteString("Unique user-hosts pairs:")
	rows, e := d.Query(`SELECT distinct(user), host FROM history
                               WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause,
		args...)
	if e != nil {
		return result.Bytes(), e
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var user string
		var host string
		if err := rows.Scan(&user, &host); err != nil {
			return result.Bytes(), fmt.Errorf("scan error in Users: %w", err)
		}
		fmt.Fprintf(&result, "\n%s@%s", user, host)
	}
	if err := rows.Err(); err != nil {
		return result.Bytes(), fmt.Errorf("rows iteration error in Users: %w", err)
	}
	return result.Bytes(), nil
}

// Demo returns some stats from the database to showcase bashistdb.
func (d Database) Demo(qp conf.QueryParams) (res []byte, e error) {
	var result bytes.Buffer

	var numUsers int
	err := d.QueryRow("SELECT count(*) FROM (SELECT distinct(user), host FROM history)").Scan(&numUsers)
	if err != nil {
		return result.Bytes(), err
	}

	var numHosts int
	err = d.QueryRow("SELECT count(distinct(host)) FROM history").Scan(&numHosts)
	if err != nil {
		return result.Bytes(), err
	}

	var numLines int
	err = d.QueryRow("SELECT count(command) FROM history").Scan(&numLines)
	if err != nil {
		return result.Bytes(), err
	}

	var numUniqueLines int
	err = d.QueryRow("SELECT count(distinct(command)) FROM history").Scan(&numUniqueLines)
	if err != nil {
		return result.Bytes(), err
	}

	qp.Kappa = 15
	restop, err := d.TopK(qp)
	if err != nil {
		return result.Bytes(), err
	}

	qp.Kappa = 10
	reslast, err := d.LastK(qp)
	if err != nil {
		return result.Bytes(), err
	}

	fmt.Fprintf(&result, "There are %d command lines (%d unique) in your database from %d users across %d hosts.\n\n", numLines, numUniqueLines, numUsers, numHosts)

	fmt.Fprintf(&result, "Top-15 commands for user %s@%s:\n", qp.User, qp.Host)
	result.Write(restop)

	fmt.Fprintf(&result, "\n\nLast 10 commands user %s@%s ran:\n", qp.User, qp.Host)
	result.Write(reslast)

	return result.Bytes(), nil
}

// ReturnRow returns a single row with no other data.
// It is useful to pipe to bash.
func (d Database) ReturnRow(qp conf.QueryParams) ([]byte, error) {
	var command string
	err := d.QueryRow("SELECT command FROM history WHERE rowid = ?", qp.Kappa).Scan(&command)
	if err != nil {
		return []byte{}, err
	}
	return []byte(command), nil
}

// DeleteRows deletes a range of rows.
func (d Database) DeleteRows(qp conf.QueryParams) ([]byte, error) {
	tx, err := d.Begin()
	if err != nil {
		return []byte{}, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`DELETE FROM history WHERE rowid=?`)
	if err != nil {
		return []byte{}, err
	}

	for i := len(qp.Rows) - 1; i >= 0; i-- {
		_, err = stmt.Exec(qp.Rows[i])
		if err != nil {
			return []byte{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return []byte{}, fmt.Errorf("commit error in DeleteRows: %w", err)
	}
	return []byte("No errors during deletion."), nil
}

// HandOver passes the oldest entries, up to limit of them, to deliver in the
// export format. If that succeeds it deletes them. It returns their number.
func (d Database) HandOver(limit int, deliver func(export []byte) error) (int, error) {
	rows, err := d.Query(`SELECT `+historyColumns+` FROM history ORDER BY datetime ASC, rowid ASC LIMIT ?`, limit)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var entries []entry
	export := result.New(conf.FORMAT_EXPORT)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return 0, fmt.Errorf("scan error in HandOver: %w", err)
		}
		entries = append(entries, e)
		e.addTo(export)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("rows iteration error in HandOver: %w", err)
	}
	if len(entries) == 0 {
		return 0, nil
	}

	if err := deliver(export.Formatted()); err != nil {
		return 0, err
	}

	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Another process may have deleted some of the entries by now, and their row
	// ids may belong to new ones. The primary key tells for sure.
	stmt, err := tx.Prepare(`DELETE FROM history WHERE user=? AND host=? AND command=? AND datetime=?`)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if _, err := stmt.Exec(e.user, e.host, e.command, e.t.UTC()); err != nil {
			return 0, err
		}
	}
	return len(entries), tx.Commit()
}

// ContentQuery returns matches of a row plus rows before or after the match.
// Think of it as grep -A(fter) / -B(efore) / -C(ontent)
// It works on 4 stages:
// 1. find matches and get their datetime
// 2. for each match, get the content asked by rowid
// 3. if the content of two matches overlap, join them
// 4. given the sets of rowids, get them from the database
func (d Database) ContentQuery(qp conf.QueryParams) ([]byte, error) {
	// Using Goland regexp library. Check DefaultQuery() for more info.
	var regex *regexp.Regexp
	var err error
	commandQuery := `AND command LIKE ? ESCAPE '\'` // This is used for normal searches. Fast.
	if qp.Regex {
		regex, err = regexp.Compile(qp.Command)
		if err != nil {
			return []byte{}, err
		}
		commandQuery = "" // For regex we filter in Go, so we fetch matching user/host rows.
	}

	filterClause, filterArgs := sessionWorkdirFilter(qp)

	// Stage 1: find matches and get their rowid and datetime in chronological order
	// so Stage 3 can merge overlapping context windows reliably.
	stage1Args := []interface{}{qp.User, qp.Host}
	if !qp.Regex {
		stage1Args = append(stage1Args, qp.Command)
	}
	stage1Args = append(stage1Args, filterArgs...)
	rows, err := d.Query(`SELECT rowid, datetime, command FROM history
                                         WHERE user LIKE ? AND host LIKE ? `+commandQuery+filterClause+`
                                         ORDER BY datetime ASC, rowid ASC`,
		stage1Args...)

	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	// Timestamps have a second resolution, so a row is placed in time by
	// its datetime and rowid together.
	type hit struct {
		rowid int
		t     time.Time
	}
	var hits []hit
	for rows.Next() {
		var h hit
		var command string
		if err := rows.Scan(&h.rowid, &h.t, &command); err != nil {
			return nil, fmt.Errorf("scan error in ContentQuery stage 1: %w", err)
		}
		switch qp.Regex {
		case true:
			if regex.MatchString(command) {
				hits = append(hits, h)
			}
		default:
			hits = append(hits, h)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error in ContentQuery stage 1: %w", err)
	}

	// Stage 2: for each match create a slice with its content by rowid
	var hitsContent [][]int
	for _, v := range hits {
		var content []int
		// Before query also includes the current command, thus is always run.
		// Rows that follow the match within its second are left out.
		beforeArgs := append([]interface{}{v.t, v.t, v.rowid, qp.User, qp.Host}, filterArgs...)
		beforeArgs = append(beforeArgs, qp.BeforeContent+1)
		beforeRows, err := d.Query(`SELECT rowid, datetime FROM
                                      (SELECT rowid, datetime FROM history
	                                     WHERE datetime <= ? AND (datetime < ? OR rowid <= ?) AND user LIKE ? AND host LIKE ?`+filterClause+`
                                         ORDER BY datetime DESC, rowid DESC LIMIT ?)
                                      ORDER BY datetime ASC, rowid ASC`,
			beforeArgs...) // Here we include current query to before
		if err != nil {
			return nil, err
		}
		for beforeRows.Next() {
			var row int
			var datetime time.Time
			if err := beforeRows.Scan(&row, &datetime); err != nil {
				_ = beforeRows.Close()
				return nil, fmt.Errorf("scan error in ContentQuery stage 2 before: %w", err)
			}
			content = append(content, row)
		}
		if err := beforeRows.Err(); err != nil {
			_ = beforeRows.Close()
			return nil, fmt.Errorf("rows iteration error in ContentQuery stage 2 before: %w", err)
		}
		_ = beforeRows.Close()

		// After runs only if needed.
		if qp.AfterContent > 0 {
			afterArgs := append([]interface{}{v.t, v.t, v.rowid, qp.User, qp.Host}, filterArgs...)
			afterArgs = append(afterArgs, qp.AfterContent)
			afterRows, err := d.Query(`SELECT rowid, datetime FROM history
	                                         WHERE datetime >= ? AND (datetime > ? OR rowid > ?) AND user LIKE ? AND host LIKE ?`+filterClause+`
                                             ORDER BY datetime ASC, rowid ASC LIMIT ?`,
				afterArgs...)
			if err != nil {
				return nil, err
			}
			for afterRows.Next() {
				var row int
				var datetime time.Time
				if err := afterRows.Scan(&row, &datetime); err != nil {
					_ = afterRows.Close()
					return nil, fmt.Errorf("scan error in ContentQuery stage 2 after: %w", err)
				}
				content = append(content, row)
			}
			if err := afterRows.Err(); err != nil {
				_ = afterRows.Close()
				return nil, fmt.Errorf("rows iteration error in ContentQuery stage 2 after: %w", err)
			}
			_ = afterRows.Close()
		}
		hitsContent = append(hitsContent, content)
	}

	// Stage 3: let's merge the sets that overlap
	for i := len(hitsContent) - 2; i >= 0; i-- {
		if len(hitsContent[i+1]) == 0 {
			continue
		}
		for k, v := range hitsContent[i] {
			if v == hitsContent[i+1][0] {
				hitsContent[i] = append(hitsContent[i][:k], hitsContent[i+1]...)
				if len(hitsContent) > i+2 {
					hitsContent = append(hitsContent[:i+1], hitsContent[i+2:]...)
				} else {
					hitsContent = hitsContent[:i+1]
				}
				break
			}
		}
	}

	var out bytes.Buffer

	// Stage 4: get the tuples for each set's rowids and add them formatted to the result
	for i := 0; i < len(hitsContent); i++ {
		// Build parameterized query with placeholders
		placeholders := make([]string, len(hitsContent[i]))
		queryArgs := make([]interface{}, len(hitsContent[i]))
		for j, v := range hitsContent[i] {
			placeholders[j] = "?"
			queryArgs[j] = v
		}
		stage4Rows, err := d.Query(`SELECT `+historyColumns+` FROM history
                                  WHERE rowid IN (`+strings.Join(placeholders, ",")+`)
                                  ORDER BY datetime ASC, rowid ASC`, queryArgs...)
		if err != nil {
			return nil, err
		}

		res := result.New(qp.Format)
		for stage4Rows.Next() {
			e, err := scanEntry(stage4Rows)
			if err != nil {
				_ = stage4Rows.Close()
				return nil, fmt.Errorf("scan error in ContentQuery stage 4: %w", err)
			}
			e.addTo(res)
		}
		if err := stage4Rows.Err(); err != nil {
			_ = stage4Rows.Close()
			return nil, fmt.Errorf("rows iteration error in ContentQuery stage 4: %w", err)
		}
		_ = stage4Rows.Close()

		out.Write(res.Formatted())
		if i < len(hitsContent)-1 {
			out.WriteString("\n------------------\n")
		}
	}
	return out.Bytes(), nil
}

// FuzzyQuery returns history entries that fuzzy-match the search term,
// ranked by match quality. It loads all candidate rows, scores them using
// the fuzzy package, and returns the top matches.
func (d Database) FuzzyQuery(qp conf.QueryParams) ([]byte, error) {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host}, filterArgs...)

	rows, err := d.Query(`SELECT `+historyColumns+` FROM history
		WHERE user LIKE ? AND host LIKE ?`+filterClause+`
		ORDER BY datetime DESC, rowid DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	// Rows arrive most recent first, so the first occurrence of a command
	// is its latest execution.
	var commands []string
	var entries []entry
	seen := make(map[string]bool)

	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("scan error in FuzzyQuery: %w", err)
		}
		if seen[e.command] {
			continue
		}
		seen[e.command] = true
		commands = append(commands, e.command)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error in FuzzyQuery: %w", err)
	}

	matches := fuzzy.Rank(qp.Command, commands)

	limit := qp.Kappa
	if limit <= 0 {
		limit = 25
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}

	res := result.New(qp.Format)
	for _, m := range matches {
		entries[m.Index].addTo(res)
	}
	return res.Formatted(), nil
}
