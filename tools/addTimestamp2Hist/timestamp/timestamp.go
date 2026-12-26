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
	"regexp"
	"strings"
	"time"
)

// timestampLine matches the lines bash writes before each command.
var timestampLine = regexp.MustCompile(`^#[0-9]+$`)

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
		if timestampLine.MatchString(line) {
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
