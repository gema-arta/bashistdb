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

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/tools/addTimestamp2Hist/timestamp"
)

const bashrcMarker = `BASHISTDB_PID=`

const appendLines = `export HISTTIMEFORMAT="%FT%T%z "
if [[ "$PROMPT_COMMAND" != *"bashistdb"* ]]; then
    [ -n "${PROMPT_COMMAND}" ] && PROMPT_COMMAND=$'\n'"${PROMPT_COMMAND}"
    export PROMPT_COMMAND='BASHISTDB_RC=$? BASHISTDB_CMD=$(history 1)
[[ $BASHISTDB_CMD == "${BASHISTDB_SENT-}" ]] || (printf "%s\n" "$BASHISTDB_CMD" | BASHISTDB_PID=${BASHISTDB_SENT+$$} BASHISTDB_EXIT=${BASHISTDB_SENT+$BASHISTDB_RC} BASHISTDB_CWD=${BASHISTDB_LASTDIR-} bashistdb 2>/dev/null &)
BASHISTDB_SENT=$BASHISTDB_CMD BASHISTDB_LASTDIR=$PWD
[[ $BASHISTDB_RC == 0 ]] || (exit $BASHISTDB_RC) && :'"${PROMPT_COMMAND}"
fi
`

// openTerminals is what remains to be done after a change of .bashrc.
const openTerminals = `Terminals that are open now still write your history without times. Run this in
each of them, including this one, before you close it:

    source ~/.bashrc

Otherwise bash takes all that they add to ~/.bash_history for a part of the last command there.`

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
	configured := strings.Contains(string(existing), bashrcMarker)
	if configured {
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
		if err := stampHistory(conf.HomeDir() + "/.bash_history"); err != nil {
			return err
		}
	}

	if !configured {
		conf.Log.Println(openTerminals)
	}
	return nil
}

// stampHistory adds the timestamps missing from a bash history file. It copies
// the original next to it first.
func stampHistory(path string) error {
	backup, err := timestamp.Update(path, 12)
	switch {
	case errors.Is(err, os.ErrNotExist):
		conf.Log.Info.Println("There is no " + path + " to add timestamps to.")
	case err != nil:
		return fmt.Errorf("could not add timestamps to bash_history: %w", err)
	case backup == "":
		conf.Log.Info.Println(path + " has timestamps already.")
	default:
		conf.Log.Println("Updated " + path + ", the original is at " + backup)
	}
	return nil
}
