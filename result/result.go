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

// Package result handles the output formatting for bashistdb.
package result

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/internal/lazyregexp"
)

// Format Strings
const (
	FORMAT_BASH_HISTORY_S = "#%d\n%s"
	FORMAT_ALL_S          = "%05d | %s | % 10s | % 10s | %6s | %s | %s"
	FORMAT_COMMAND_LINE_S = "%d %s"
	FORMAT_TIMESTAMP_S    = "%s: %s"
	FORMAT_LOG_S          = "%s %s@%s [%s] %s"
	FORMAT_JSON_S         = "" // We use encoding/json for JSON
	FORMAT_EXPORT_S       = "%s %s %s %s %s %s"
	FORMAT_EXPORT_ESC_S   = "%%%s %s %s %s %s %s %s" // All but the exit code and the datetime are percent-encoded
	FORMAT_ROWS_S         = "%d"
	FORMAT_RECENT_S       = "%s%s # rtime@ %s" // The command, what fills its last line, the time
)

// EXPORT_VERSION goes up when the export format gets something that older
// versions can not import. It started at 1 with the exit codes.
const EXPORT_VERSION = 1

// recentWidth is how wide the last line of a command is at least in FORMAT_RECENT.
const recentWidth = 50

// These switch the color of a terminal.
const (
	red     = "\x1b[31m"
	yellow  = "\x1b[33m"
	noColor = "\x1b[0m"
)

// A Result is used to store the formatted output of a query.
// Result's methods are responsible for formatting according to
// requested output format.
type Result struct {
	out     Writer
	written *bool // we use this to work around json not accepting a trailing comma
	format  string
	color   bool
	digits  *int // we use this to set the width of the count column to that of the first result (max)
}

// Golang's RFC3339 does not comply with all RFC3339 representations
const RFC3339alt = "2006-01-02T15:04:05-0700"

// timeString prints a time as Time.String does, except that the offset does
// not appear a second time in place of a zone name that the zone lacks.
func timeString(t time.Time) string {
	layout := "2006-01-02 15:04:05.999999999 -0700"
	if name, _ := t.Zone(); name != "" {
		layout += " MST"
	}
	return t.Format(layout)
}

// A Writer takes the output of a Result. Both bytes.Buffer and bufio.Writer are
// one. A Result does not look at its errors: the former has none and the latter
// returns them from Flush.
type Writer interface {
	io.Writer
	io.ByteWriter
	io.StringWriter
}

// New returns a new Result that writes to out as rows are added. Call End after the last one.
func New(out Writer, format string) *Result {
	if format == conf.FORMAT_JSON {
		_, _ = out.WriteString("[\n")
	}
	w := false
	d := 0
	return &Result{out: out, written: &w, format: format, digits: &d}
}

// ForQuery returns a new Result for the output of a query.
func ForQuery(out Writer, qp conf.QueryParams) *Result {
	r := New(out, qp.Format)
	r.color = qp.Color
	return r
}

// A rowJSON is an internal struct to use with json.Marshal
type rowJSON struct {
	Row                                              int
	Datetime, User, Host, Command, ShellPID, Workdir string
}

// AddRow adds a query row to a Result struct. This function is not thread safe!
func (r Result) AddRow(row int, user, host, command, shellpid, workdir, exitcode string, datetime time.Time) {
	var f string

	switch *r.written {
	case true:
		switch r.format {
		case conf.FORMAT_JSON:
			_, _ = r.out.WriteString(",\n")
		case conf.FORMAT_ROWS:
			_, _ = r.out.WriteString(",")
		default:
			_ = r.out.WriteByte('\n')
		}
	default:
		*r.written = true
	}

	switch r.format {
	case conf.FORMAT_ALL:
		f = fmt.Sprintf(FORMAT_ALL_S, row, timeString(datetime), user, host, shellpid, workdir, command)
	case conf.FORMAT_BASH_HISTORY:
		f = fmt.Sprintf(FORMAT_BASH_HISTORY_S, datetime.Unix(), command)
	case conf.FORMAT_TIMESTAMP:
		f = fmt.Sprintf(FORMAT_TIMESTAMP_S, timeString(datetime), command)
	case conf.FORMAT_LOG:
		f = fmt.Sprintf(FORMAT_LOG_S, datetime.Format(RFC3339alt), user, host, workdir, command)
	case conf.FORMAT_JSON:
		b, err := json.Marshal(rowJSON{row, datetime.Format(RFC3339alt), user, host, command, shellpid, workdir})
		if err != nil {
			_, _ = fmt.Fprintf(r.out, `{"error": "json marshal failed: %s"}`, err.Error())
		} else {
			_, _ = r.out.Write(b)
		}
		f = ""
	case conf.FORMAT_EXPORT:
		f = exportEntry(user, host, command, shellpid, workdir, exitcode, datetime.Format(RFC3339alt))
	case conf.FORMAT_ROWS:
		f = fmt.Sprintf(FORMAT_ROWS_S, row)
	case conf.FORMAT_RECENT:
		at := datetime.Format("2006-01-02 15:04:05")
		last := command[strings.LastIndexByte(command, '\n')+1:]
		fill := strings.Repeat(" ", max(0, recentWidth-utf8.RuneCountInString(last)))
		mark := "✅"
		if exitcode != "0" {
			mark = "❌"
		}
		if r.color {
			at = yellow + at + noColor
			if exitcode != "" && exitcode != "0" {
				command, exitcode = red+command+noColor, red+exitcode+noColor
			}
		}
		f = fmt.Sprintf(FORMAT_RECENT_S, command, fill, at)
		if exitcode != "" {
			f += " exit " + exitcode + " " + mark
		}
	case conf.FORMAT_COMMAND_LINE:
		fallthrough
	default:
		f = fmt.Sprintf(FORMAT_COMMAND_LINE_S, row, command)

	}
	_, _ = r.out.WriteString(f)
}

var (
	plainName = lazyregexp.New(`^[^\s%]+$`)
	plainPID  = lazyregexp.New(`^[0-9]*$`)
)

// exportEntry formats an entry so that bashistdb can import it again. Entries
// are plain as long as they can be, since this is what older versions read:
//
//	USER HOSTNAME PID URL_ENCODED_CWD RFC3339_DATETIME COMMAND
//
// Commands of many lines, names with spaces and exit codes do not fit in there.
// Such an entry starts with a percent sign, followed by the exit code if it is
// known, and has all its fields percent-encoded.
func exportEntry(user, host, command, shellpid, workdir, exitcode, datetime string) string {
	if exitcode != "" || !plainName().MatchString(user) || !plainName().MatchString(host) || !plainPID().MatchString(shellpid) ||
		strings.Contains(command, "\n") || strings.HasPrefix(command, " ") {
		return fmt.Sprintf(FORMAT_EXPORT_ESC_S, exitcode, url.PathEscape(user), url.PathEscape(host),
			url.PathEscape(shellpid), url.PathEscape(workdir), datetime, url.PathEscape(command))
	}
	// Plain entries need something in place of empty fields.
	if shellpid == "" {
		shellpid = "0"
	}
	if workdir == "" {
		workdir = "."
	}
	return fmt.Sprintf(FORMAT_EXPORT_S, user, host, shellpid, url.PathEscape(workdir), datetime, command)
}

// Separate marks a gap between the rows added so far and those that follow. The
// formats that are meant for programs have no such thing.
func (r Result) Separate() {
	switch r.format {
	case conf.FORMAT_JSON, conf.FORMAT_EXPORT, conf.FORMAT_ROWS, conf.FORMAT_BASH_HISTORY:
	default:
		_, _ = r.out.WriteString("\n------------------")
	}
}

// End writes what the format needs after the last row.
func (r Result) End() {
	if r.format == conf.FORMAT_JSON {
		_, _ = r.out.WriteString("\n]")
	}
}

// AddCountRow adds a count query row to a Result struct. This function is not thread safe!
// It is used by TopK database function.
func (r Result) AddCountRow(count int, command string) {
	var f string

	switch *r.written {
	case true:
		_, _ = r.out.WriteString("\n")
	default:
		*r.written = true
		*r.digits = digits(count)
	}

	f = fmt.Sprintf("%[2]*.[1]d | %[3]s", count, *r.digits, command)

	_, _ = r.out.WriteString(f)
}

func digits(n int) int {
	if n < 10 {
		return 1
	}
	return digits(n/10) + 1
}
