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
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/fuzzy"
	"github.com/andmarios/bashistdb/result"
)

// historyColumns are the columns scanEntry expects.
const historyColumns = "rowid, user, host, command, datetime, shellpid, workdir, utcoffset, exitcode"

// An entry is a row of the history table.
type entry struct {
	row                                    int
	user, host, command, shellpid, workdir string
	exitcode                               string    // Empty if it is not known.
	t                                      time.Time // In the time zone the command ran.
}

// scanEntry reads a row of a query for historyColumns.
func scanEntry(row interface{ Scan(...interface{}) error }) (entry, error) {
	var e entry
	var offset int
	var exitcode sql.NullString
	if err := row.Scan(&e.row, &e.user, &e.host, &e.command, &e.t, &e.shellpid, &e.workdir, &offset, &exitcode); err != nil {
		return entry{}, err
	}
	e.exitcode = exitcode.String
	if offset != 0 {
		e.t = e.t.In(time.FixedZone("", offset))
	}
	return e, nil
}

// addTo adds the entry to a result.
func (e entry) addTo(res *result.Result) {
	res.AddRow(e.row, e.user, e.host, e.command, e.shellpid, e.workdir, e.exitcode, e.t)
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
func (d Database) TopK(out result.Writer, qp conf.QueryParams) error {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host, qp.Command}, filterArgs...)
	args = append(args, qp.Kappa)
	rows, err := d.Query(`SELECT command, count(*) as count FROM history
                               WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause+`
                               GROUP BY command ORDER BY count DESC LIMIT ?`,
		args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	res := result.New(out, "")
	for rows.Next() {
		var command string
		var count int
		if err := rows.Scan(&command, &count); err != nil {
			return fmt.Errorf("scan error in TopK: %w", err)
		}
		res.AddCountRow(count, command)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in TopK: %w", err)
	}
	res.End()
	return nil
}

// LastK returns the k most recent command lines in history
func (d Database) LastK(out result.Writer, qp conf.QueryParams) error {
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
		return err
	}
	defer func() { _ = rows.Close() }()

	res := result.ForQuery(out, qp)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return fmt.Errorf("scan error in LastK: %w", err)
		}
		e.addTo(res)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in LastK: %w", err)
	}
	res.End()
	return nil
}

// addRows adds the entries with the given row ids to a result, in that order.
// Entries that have been deleted in the meantime are left out.
func (d Database) addRows(res *result.Result, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	// SQLite limits the parameters of a query, but a list is just one of them.
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := d.Query(`SELECT `+historyColumns+` FROM history
                                        JOIN (SELECT key AS place, value AS id FROM json_each(?)) ON rowid = id
                                        ORDER BY place`, string(list))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return fmt.Errorf("scan error in addRows: %w", err)
		}
		e.addTo(res)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in addRows: %w", err)
	}
	return nil
}

// DefaultQuery returns history within the search criteria in the format requested
func (d Database) DefaultQuery(out result.Writer, qp conf.QueryParams) error {
	// SQLite's regexp extension is problematic; most systems don't have it, loading
	// it is extremely error prone (almost impossible to get right), even we manage
	// to load it, it doesn't seem to work with our queries. Thus I use go's regexp
	// library. This makes bashistdb slower when in regexp mode since it has to process
	// all the history entries itself. Also it makes difficult to add pcre support
	// to anything but the DefaultQuery
	if qp.Regex {
		return d.regexQuery(out, qp)
	}
	rows, err := d.queryHistory(historyColumns, `AND command LIKE ? ESCAPE '\'`, []interface{}{qp.Command}, qp)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	res := result.ForQuery(out, qp)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return fmt.Errorf("scan error in DefaultQuery: %w", err)
		}
		e.addTo(res)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in DefaultQuery: %w", err)
	}
	res.End()
	return nil
}

// regexQuery is the DefaultQuery for regular expressions. Reading a whole entry
// takes longer than matching its command, so it does that for matches only.
func (d Database) regexQuery(out result.Writer, qp conf.QueryParams) error {
	regex, err := regexp.Compile(qp.Command)
	if err != nil {
		return err
	}
	rows, err := d.queryHistory(`rowid, command`, ``, nil, qp)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var matches []int
	for rows.Next() {
		var row int
		var command string
		if err := rows.Scan(&row, &command); err != nil {
			return fmt.Errorf("scan error in regexQuery: %w", err)
		}
		if regex.MatchString(command) {
			matches = append(matches, row)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in regexQuery: %w", err)
	}

	res := result.ForQuery(out, qp)
	if err := d.addRows(res, matches); err != nil {
		return err
	}
	res.End()
	return nil
}

// queryHistory queries history within the search criteria, in chronological
// order. The criterion for the command is up to the caller.
func (d Database) queryHistory(columns, commandClause string, commandArgs []interface{}, qp conf.QueryParams) (*sql.Rows, error) {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host}, commandArgs...)
	args = append(args, filterArgs...)
	unique := ""
	if qp.Unique {
		// Each command by its most recent execution (SQLite's MAX() rule, see LastK).
		unique = `GROUP BY command HAVING datetime = MAX(datetime)`
	}
	return d.Query(`SELECT `+columns+` FROM history
                                        WHERE user LIKE ? AND host LIKE ? `+commandClause+filterClause+`
                                        `+unique+` ORDER BY datetime ASC, rowid ASC`,
		args...)
}

// RunQuery returns the result of a query.
func (d Database) RunQuery(p conf.QueryParams) ([]byte, error) {
	var out bytes.Buffer
	if err := d.WriteQuery(&out, p); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// WriteQuery runs a query and writes its result as it reads it. If it returns
// an error, a part of the result may have been written.
func (d Database) WriteQuery(out result.Writer, p conf.QueryParams) error {
	switch p.Type {
	case conf.QUERY:
		return d.DefaultQuery(out, p)
	case conf.QUERY_LASTK:
		return d.LastK(out, p)
	case conf.QUERY_TOPK:
		return d.TopK(out, p)
	case conf.QUERY_USERS:
		return d.Users(out, p)
	case conf.QUERY_DEMO:
		return d.Demo(out, p)
	case conf.QUERY_ROW:
		return d.ReturnRow(out, p)
	case conf.DELETE:
		return d.DeleteRows(out, p)
	case conf.QUERY_CONTENT:
		return d.ContentQuery(out, p)
	case conf.QUERY_FUZZY:
		return d.FuzzyQuery(out, p)
	}

	return errors.New("unknown query type")
}

// Users returns unique user@host pairs from the database.
func (d Database) Users(out result.Writer, qp conf.QueryParams) error {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host, qp.Command}, filterArgs...)
	_, _ = out.WriteString("Unique user-hosts pairs:")
	rows, err := d.Query(`SELECT distinct(user), host FROM history
                               WHERE user LIKE ? AND host LIKE ? AND command LIKE ? ESCAPE '\'`+filterClause,
		args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var user string
		var host string
		if err := rows.Scan(&user, &host); err != nil {
			return fmt.Errorf("scan error in Users: %w", err)
		}
		_, _ = fmt.Fprintf(out, "\n%s@%s", user, host)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in Users: %w", err)
	}
	return nil
}

// Demo returns some stats from the database to showcase bashistdb.
func (d Database) Demo(out result.Writer, qp conf.QueryParams) error {
	var numUsers int
	err := d.QueryRow("SELECT count(*) FROM (SELECT distinct(user), host FROM history)").Scan(&numUsers)
	if err != nil {
		return err
	}

	var numHosts int
	err = d.QueryRow("SELECT count(distinct(host)) FROM history").Scan(&numHosts)
	if err != nil {
		return err
	}

	var numLines int
	err = d.QueryRow("SELECT count(command) FROM history").Scan(&numLines)
	if err != nil {
		return err
	}

	var numUniqueLines int
	err = d.QueryRow("SELECT count(distinct(command)) FROM history").Scan(&numUniqueLines)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "There are %d command lines (%d unique) in your database from %d users across %d hosts.\n\n", numLines, numUniqueLines, numUsers, numHosts)

	_, _ = fmt.Fprintf(out, "Top-15 commands for user %s@%s:\n", qp.User, qp.Host)
	qp.Kappa = 15
	if err := d.TopK(out, qp); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "\n\nLast 10 commands user %s@%s ran:\n", qp.User, qp.Host)
	qp.Kappa = 10
	return d.LastK(out, qp)
}

// ReturnRow returns a single row with no other data.
// It is useful to pipe to bash.
func (d Database) ReturnRow(out result.Writer, qp conf.QueryParams) error {
	var command string
	err := d.QueryRow("SELECT command FROM history WHERE rowid = ?", qp.Kappa).Scan(&command)
	if err != nil {
		return err
	}
	_, _ = out.WriteString(command)
	return nil
}

// DeleteRows deletes the rows with the given row ids. It fails if there are none of them.
func (d Database) DeleteRows(out result.Writer, qp conf.QueryParams) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`DELETE FROM history WHERE rowid=?`)
	if err != nil {
		return err
	}

	var deleted int64
	for i := len(qp.Rows) - 1; i >= 0; i-- {
		res, err := stmt.Exec(qp.Rows[i])
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		deleted += n
	}
	if deleted == 0 {
		return errors.New("there are no such rows to delete")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit error in DeleteRows: %w", err)
	}
	_, _ = fmt.Fprintf(out, "Deleted %d of %d rows.", deleted, len(qp.Rows))
	if err := d.emptyLog(); err != nil {
		_, _ = fmt.Fprintf(out, " Their text is still in the write-ahead log of the database (%s).", err)
	}
	return nil
}

// emptyLog empties the write-ahead log, which still has the pages from before
// the latest changes. SQLite does so when the last user closes the database, but
// a server never does. It has to wait for everyone who reads, and nobody can
// write in the meantime, so it gives up early.
func (d Database) emptyLog() error {
	ctx := context.Background()
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	var timeout int
	if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout = 500`); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA busy_timeout = %d`, timeout)) }()

	var busy, frames, moved int
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &moved); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("others are using it")
	}
	return nil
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
	var out bytes.Buffer
	export := result.New(&out, conf.FORMAT_EXPORT)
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
	export.End()
	if len(entries) == 0 {
		return 0, nil
	}

	if err := deliver(out.Bytes()); err != nil {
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
// Like grep, it goes through the history once and marks the gaps between
// groups of rows that do not follow each other.
func (d Database) ContentQuery(out result.Writer, qp conf.QueryParams) error {
	groups, err := d.contentGroups(qp)
	if err != nil {
		return err
	}
	stmt, err := d.Prepare(`SELECT ` + historyColumns + ` FROM history WHERE rowid = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	res := result.ForQuery(out, qp)
	for i, group := range groups {
		if i > 0 {
			res.Separate()
		}
		for _, row := range group {
			e, err := scanEntry(stmt.QueryRow(row))
			if errors.Is(err, sql.ErrNoRows) {
				continue // Deleted in the meantime
			}
			if err != nil {
				return fmt.Errorf("scan error in ContentQuery: %w", err)
			}
			e.addTo(res)
		}
	}
	res.End()
	return nil
}

// contentGroups finds the rows for ContentQuery. It returns the row ids of each
// group in chronological order. Most of the history is of no interest, so it
// reads as little as possible of it.
func (d Database) contentGroups(qp conf.QueryParams) ([][]int, error) {
	var regex *regexp.Regexp
	match, args := `command LIKE ? ESCAPE '\', ''`, []interface{}{qp.Command}
	if qp.Regex { // Using Go's regexp library. Check DefaultQuery() for more info.
		var err error
		if regex, err = regexp.Compile(qp.Command); err != nil {
			return nil, err
		}
		match, args = `0, command`, nil
	}
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args = append(args, qp.User, qp.Host)
	args = append(args, filterArgs...)

	// Timestamps have a second resolution; rowid keeps commands run within a
	// second in execution order.
	rows, err := d.Query(`SELECT rowid, `+match+` FROM history
                                         WHERE user LIKE ? AND host LIKE ?`+filterClause+`
                                         ORDER BY datetime ASC, rowid ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var groups [][]int
	var before []int // Latest rows left out so far, in case a match follows
	after := 0       // Rows still to add after the latest match
	gap := true      // Whether rows were left out for good since the latest group
	for rows.Next() {
		var row int
		var hit bool
		var command string
		if err := rows.Scan(&row, &hit, &command); err != nil {
			return nil, fmt.Errorf("scan error in ContentQuery: %w", err)
		}
		if qp.Regex {
			hit = regex.MatchString(command)
		}
		switch {
		case hit:
			if gap {
				groups = append(groups, nil)
			}
			last := &groups[len(groups)-1]
			*last = append(append(*last, before...), row)
			before, after, gap = before[:0], qp.AfterContent, false
		case after > 0:
			last := &groups[len(groups)-1]
			*last = append(*last, row)
			after--
		default:
			before = append(before, row)
			if len(before) > qp.BeforeContent {
				before, gap = before[1:], true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error in ContentQuery: %w", err)
	}
	return groups, nil
}

// FuzzyQuery returns history entries that fuzzy-match the search term,
// ranked by match quality. It loads all candidate commands, scores them using
// the fuzzy package, and returns the entries of the top matches.
func (d Database) FuzzyQuery(out result.Writer, qp conf.QueryParams) error {
	filterClause, filterArgs := sessionWorkdirFilter(qp)
	args := append([]interface{}{qp.User, qp.Host}, filterArgs...)

	rows, err := d.Query(`SELECT rowid, command FROM history
		WHERE user LIKE ? AND host LIKE ?`+filterClause+`
		ORDER BY datetime DESC, rowid DESC`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	// Rows arrive most recent first, so the first occurrence of a command
	// is its latest execution.
	var commands []string
	var ids []int
	seen := make(map[string]bool)

	for rows.Next() {
		var row int
		var command string
		if err := rows.Scan(&row, &command); err != nil {
			return fmt.Errorf("scan error in FuzzyQuery: %w", err)
		}
		if seen[command] {
			continue
		}
		seen[command] = true
		commands = append(commands, command)
		ids = append(ids, row)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("rows iteration error in FuzzyQuery: %w", err)
	}

	matches := fuzzy.Rank(qp.Command, commands)

	limit := qp.Kappa
	if limit <= 0 {
		limit = 25
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}

	best := make([]int, len(matches))
	for i, m := range matches {
		best[i] = ids[m.Index]
	}
	res := result.ForQuery(out, qp)
	if err := d.addRows(res, best); err != nil {
		return err
	}
	res.End()
	return nil
}
