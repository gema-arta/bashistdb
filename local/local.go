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

// Package local manages the local operation of bashistdb.
package local

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
)

// outputBuffer is how much of a result to collect before writing it. A result
// that fits is written once the query is over, so a query that fails prints
// nothing and a pager does not keep the database busy. The memory is taken as
// it is needed.
const outputBuffer = 1 << 20

// A counter counts the bytes written to a Writer.
type counter struct {
	io.Writer
	written int
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.written += n
	return n, err
}

// Run is the local process of bashistdb.
func Run() error {
	db, err := database.New()
	if err != nil {
		return fmt.Errorf("failed to load database: %w", err)
	}
	defer func() { _ = db.Close() }()

	switch conf.Operation {
	case conf.OP_IMPORT:
		r := bufio.NewReader(os.Stdin)
		// Only the prompt sets it. For the first command, it is empty.
		shellpid, fromPrompt := os.LookupEnv("BASHISTDB_PID")
		workdir := os.Getenv("BASHISTDB_CWD")
		exitcode := os.Getenv("BASHISTDB_EXIT")
		add := db.AddFromBuffer
		if fromPrompt {
			add = db.AddFromPrompt
		}
		stats, err := add(r, conf.User, conf.Hostname, shellpid, workdir, exitcode)
		if errors.Is(err, database.ErrNoTimes) {
			return err
		}
		if err != nil {
			return fmt.Errorf("error while processing stdin: %w", err)
		}
		// We print to log because we usually want this to be quiet
		// as we may run it every time we hit ENTER in a bash prompt.
		conf.Log.Info.Println(stats)
	case conf.OP_QUERY:
		stdout := &counter{Writer: os.Stdout}
		out := bufio.NewWriterSize(stdout, outputBuffer)
		if err := db.WriteQuery(out, conf.QParams); err != nil {
			return err
		}
		size := stdout.written + out.Buffered()
		_ = out.WriteByte('\n')
		if err := out.Flush(); err != nil {
			return fmt.Errorf("could not write the result: %w", err)
		}
		conf.HintIfEmpty(size)
	}
	return nil
}
