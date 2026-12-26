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
Package setup provides functions to setup your system for bashistdb.
*/
package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/tools/addTimestamp2Hist/timestamp"
)

const bashrcMarker = `BASHISTDB_PID=`

const appendLines = `export HISTTIMEFORMAT="%FT%T%z "
if [[ "$PROMPT_COMMAND" != *"bashistdb"* ]]; then
    [ -n "${PROMPT_COMMAND}" ] && PROMPT_COMMAND="${PROMPT_COMMAND}"$'\n'
    export PROMPT_COMMAND="${PROMPT_COMMAND}"'BASHISTDB_CMD=$(history 1)
[[ $BASHISTDB_CMD == "${BASHISTDB_SENT-}" ]] || (printf "%s\n" "$BASHISTDB_CMD" | BASHISTDB_PID=$$ BASHISTDB_CWD=${BASHISTDB_LASTDIR:-$PWD} bashistdb 2>/dev/null &)
BASHISTDB_SENT=$BASHISTDB_CMD BASHISTDB_LASTDIR=$PWD'
fi
`

// Apply configures your system to use bashistdb:
//  1. It appends to your ~/.bashrc two lines to make your history timestamped
//     and your prompt send your commands to bashistdb.
//  2. It (optionally) adds timestamps to your current history file, so it can
//     be used with bashistdb, and keeps a copy of the original. This step is
//     also safe to run many times.
func Apply(write bool) error {
	// Setup bashrc for bashistdb (idempotent if already configured)
	bashrc := conf.HomeDir() + "/.bashrc"
	existing, err := os.ReadFile(bashrc)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not read bashrc: %w", err)
	}
	if strings.Contains(string(existing), bashrcMarker) {
		conf.Log.Info.Println(bashrc + " already contains bashistdb configuration.")
	} else {
		f, err := os.OpenFile(bashrc, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("could not open bashrc: %w", err)
		}
		defer func() { _ = f.Close() }()

		lines := appendLines
		if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
			lines = "\n" + lines
		}
		if _, err = f.WriteString(lines); err != nil {
			return fmt.Errorf("could not write bashrc: %w", err)
		}
		conf.Log.Println("Updated " + bashrc + ", appended: \n" + appendLines)
	}

	// Convert bash_history
	if write {
		return stampHistory(conf.HomeDir() + "/.bash_history")
	}

	return nil
}

// stampHistory adds the timestamps missing from a bash history file. It copies
// the original next to it first.
func stampHistory(path string) error {
	historyIn, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		conf.Log.Info.Println("There is no " + path + " to add timestamps to.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not read bash_history: %w", err)
	}

	historyOut := timestamp.Convert(historyIn, 12)
	if bytes.Equal(historyIn, historyOut) {
		conf.Log.Info.Println(path + " has timestamps already.")
		return nil
	}

	backup := path + ".bak-" + time.Now().Format("20060102T150405")
	if err := writeNew(backup, historyIn); err != nil {
		return fmt.Errorf("could not copy bash_history: %w", err)
	}
	if err := os.WriteFile(path, historyOut, 0600); err != nil {
		return fmt.Errorf("could not write bash_history: %w", err)
	}
	conf.Log.Println("Updated " + path + ", the original is at " + backup)
	return nil
}

// writeNew writes a file that must not exist yet.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
