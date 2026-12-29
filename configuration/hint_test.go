package configuration

import (
	"bytes"
	"strings"
	"testing"
)

// The query ends the options, so “git -f json” searches for just that. It may be
// what the user wants, as in “cp -r”, unless there is no such command.
func TestHintAtOptionsInTheQuery(t *testing.T) {
	const empty, some = 0, 100
	for _, tt := range []struct {
		args string
		size int
		want string // Has to be in the hint; there should be none if this is empty.
	}{
		{"git -f json", empty, "-f"},
		{"git --format=json", empty, "--format=json"},
		{"-f json git -g", len("[\n\n]"), "-g"},
		{"-lastk 5 git -g", empty, "-g"},
		{"git -A5", empty, "-A5"},
		{"git -f json", some, ""},
		{"-f json git", len("[\n\n]"), ""},
		{"git commit --amend", empty, ""},
		{"ls - -", empty, ""},
	} {
		resetFlags(append([]string{"cmd"}, strings.Fields(tt.args)...)...)
		if err := parse(); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		Log.SetOutput(&out)
		HintIfEmpty(tt.size)
		if got := out.String(); (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%q with a result of %d bytes: the hint should have %q, got %q", tt.args, tt.size, tt.want, got)
		}
	}
}
