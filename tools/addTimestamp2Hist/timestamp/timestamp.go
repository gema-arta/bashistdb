/*
Package timestamp adds timestamps to an untimestamped
bash history. You may choose the starting date as X months
before now. Then the function will add timestamps at equal
intervals for every line in history.
*/
package timestamp

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/andmarios/bashistdb/internal/lazyregexp"
)

// timestampLine matches the lines bash writes before each command.
var timestampLine = lazyregexp.New(`^#[0-9]+$`)

// Convert takes the content of a bash history file and number of months
// to span the non-timestamped lines accross.
// It adds a timestamp to every line before the first one that has a timestamp
// already. From there on the history stays as it is: for bash a timestamp
// covers all lines up to the next one, so a line without a timestamp of its own
// belongs to a command that spans several lines.
// Thus it is *safe* to run many times.
func Convert(history []byte, months int) []byte {
	// Split input to lines
	lines := strings.Split(string(history), "\n")

	// Calculate time now, start time and num of lines equal spaces in between
	now := time.Now()
	since := now.AddDate(0, -1*months, 0)
	space := now.Sub(since) / time.Duration(len(lines))

	var out bytes.Buffer
	for i, line := range lines {
		if timestampLine().MatchString(line) {
			rest := strings.Join(lines[i:], "\n")
			out.WriteString(rest)
			if !strings.HasSuffix(rest, "\n") {
				out.WriteByte('\n')
			}
			break
		}
		if line != "" { // Line not timestamped and not empty?
			fmt.Fprintf(&out, "#%d\n", since.Unix()+int64(i)*int64(space.Seconds()))
			fmt.Fprintf(&out, "%s\n", line)
		}
	}
	return out.Bytes()
}

// Update adds the timestamps missing from a history file, see Convert. It
// copies the original next to it first and returns the path of the copy, which
// is empty if there was nothing to change.
func Update(path string, months int) (backup string, err error) {
	original, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	converted := Convert(original, months)
	if bytes.Equal(original, converted) {
		return "", nil
	}
	backup = path + ".bak-" + time.Now().Format("20060102T150405")
	if err := writeNew(backup, original); err != nil {
		return "", fmt.Errorf("could not copy the original: %w", err)
	}
	return backup, os.WriteFile(path, converted, 0600)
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
