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
	"bufio"
	"bytes"
	"io"
	"strings"
)

// A line is a line of input, without its newline.
type line struct {
	text  string
	kind  int // What the line is: otherLine, historyLine or exportLine
	entry     // What it holds, unless it is an otherLine
}

// lines reads history line by line and tells which lines start an entry.
//
// A command may have lines that look like entries, e.g. if somebody pasted a
// part of the history into a here-document. They can be told apart because the
// history command numbers its entries one by one. So, if the entry with the next
// number is yet to come, what is before it belongs to the command.
//
// This is not so if people put the input together from several files or let grep
// choose the entries. There a line only belongs to a command that can go on, and
// if in doubt it is an entry.
type lines struct {
	r          *bufio.Reader
	fromPrompt bool   // See AddFromPrompt.
	ahead      []line // Lines read but not returned yet
	end        error  // What follows after them, once it is known; io.EOF is the usual end

	started bool   // Whether there was a line already
	open    bool   // Whether the latest entry is of the history command, so its command may go on
	number  int    // The number of that entry
	hereDoc bool   // Whether that command may have a here-document
	quotes  [3]int // How many quotes of each kind that command has
	within  int    // How many of the next lines belong to that command for sure
}

// maxAhead is how many lines to read ahead in search of an entry.
const maxAhead = 1000

// next returns the next line, or false at the end of the input. A line that looks
// like an entry but belongs to a command is an otherLine and disguised.
func (l *lines) next() (next line, disguised, ok bool) {
	if !l.read(1) {
		return line{}, false, false
	}
	next = l.ahead[0]
	l.ahead = l.ahead[1:]
	if l.within > 0 {
		l.within--
		disguised = next.kind != otherLine
	} else if next.kind != otherLine && !l.follows(next) {
		if l.fromPrompt {
			disguised = l.started
		} else if l.open && l.canGoOn() {
			if n, found := l.untilNext(next); found {
				l.within, disguised = n, true
			}
		}
	}
	if disguised {
		next.kind = otherLine
	}

	l.started = true
	switch next.kind {
	case historyLine:
		l.open, l.number, l.hereDoc, l.quotes = true, next.number, false, [3]int{}
		l.look(next.command)
	case exportLine:
		l.open = false
	case otherLine:
		if l.open {
			l.look(next.text)
		}
	}
	return next, disguised, true
}

// read makes sure that there are n lines ahead. It returns false if the input ends before that.
func (l *lines) read(n int) bool {
	for len(l.ahead) < n && l.end == nil {
		text, err := l.r.ReadString('\n')
		l.end = err
		if err != nil && (err != io.EOF || text == "") {
			break
		}
		text = strings.TrimSuffix(text, "\n")
		e, kind := parseEntry(text)
		l.ahead = append(l.ahead, line{text, kind, e})
	}
	return len(l.ahead) >= n
}

// follows tells whether an entry comes right after the open one in the history.
func (l *lines) follows(next line) bool {
	return l.open && next.kind == historyLine && next.number == l.number+1
}

// untilNext looks for the entry that follows the open one in the history. It
// returns how many lines there are between the given line and that entry.
func (l *lines) untilNext(first line) (n int, found bool) {
	latest := first
	for ; n < maxAhead && l.read(n+1); n++ {
		next := l.ahead[n]
		if l.follows(next) {
			// If its number also follows that of the entry before it, this is another file.
			return n, latest.kind != historyLine || latest.number != l.number
		}
		if next.kind == historyLine {
			latest = next
		}
	}
	return 0, false
}

// look takes note of what a part of the open command says about its end.
func (l *lines) look(part string) {
	l.hereDoc = l.hereDoc || strings.Contains(part, "<<")
	for i, quote := range []string{`"`, `'`, "`"} {
		l.quotes[i] += strings.Count(part, quote)
	}
}

// canGoOn tells whether the open command may have more lines. This is a guess:
// only bash knows where a here-document or a quoted string ends.
func (l *lines) canGoOn() bool {
	return l.hereDoc || l.quotes[0]%2 == 1 || l.quotes[1]%2 == 1 || l.quotes[2]%2 == 1
}

// Split takes the commands out of a history that older servers cut in pieces,
// because they have lines that look like entries. It returns the rest of the
// history and these commands, each for AddFromPrompt. If nothing in the history
// can be imported, the error is ErrNoTimes.
func Split(history []byte, fromPrompt bool) (rest []byte, commands [][]byte, err error) {
	in := lines{r: bufio.NewReader(bytes.NewReader(history)), fromPrompt: fromPrompt}
	start, end := 0, 0 // Of the latest entry
	copied := 0        // How much of the history is in rest or in commands
	entries, special := false, false
	finish := func() {
		if special {
			rest = append(rest, history[copied:start]...)
			commands = append(commands, history[start:end])
			copied = end
		}
		start, special = end, false
	}
	for {
		next, disguised, ok := in.next()
		if !ok {
			break
		}
		if next.kind != otherLine {
			finish()
			entries = true
		} else if strings.TrimSpace(next.text) != "" {
			err = ErrNoTimes
		}
		special = special || disguised
		end = min(end+len(next.text)+1, len(history)) // The last line may lack its newline.
	}
	finish()
	if entries {
		err = nil
	}
	switch {
	case err != nil:
		return nil, nil, err
	case commands == nil:
		return history, nil, nil
	case fromPrompt:
		// The numbers have to stay complete.
		return nil, [][]byte{history}, nil
	}
	return append(rest, history[copied:]...), commands, nil
}
