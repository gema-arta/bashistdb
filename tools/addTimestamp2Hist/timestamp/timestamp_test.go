package timestamp

import (
	"regexp"
	"testing"
)

func TestConvertTrailingTimestamp(t *testing.T) {
	// When the last line of the history is a timestamp with no following command,
	// Convert should handle it gracefully without panicking.
	input := []byte("#1234567890\n")
	// This should not panic
	result := Convert(input, 12)
	if result == nil {
		t.Fatal("Convert returned nil")
	}
}

func TestConvertNormal(t *testing.T) {
	// Regression: normal timestamped history should still work.
	input := []byte("#1234567890\nls\n#1234567895\npwd\n")
	result := Convert(input, 12)
	if result == nil {
		t.Fatal("Convert returned nil")
	}
	s := string(result)
	if len(s) == 0 {
		t.Fatal("Convert returned empty result for valid input")
	}
}

func TestConvertEmptyInput(t *testing.T) {
	// Empty input should not panic; nil or empty output is fine.
	input := []byte("")
	_ = Convert(input, 12)
}

// A timestamp covers every line up to the next one, as it does for bash.
func TestConvertKeepsMultiLineCommands(t *testing.T) {
	const history = "#1234567890\ncat <<EOF > x\nline one\n\n# note\nEOF\n#1234567895\nls\n"
	if got := string(Convert([]byte(history), 12)); got != history {
		t.Errorf("a timestamped history should stay as it is.\nWanted: %q\nGot   : %q", history, got)
	}
}

func TestConvertStampsLinesBeforeTheFirstTimestamp(t *testing.T) {
	const history = "ls\n\n#a comment\n#1234567890\nfor i in 1 2; do\n  echo $i\ndone\n"
	want := regexp.MustCompile(`^#\d+\nls\n#\d+\n#a comment\n#1234567890\nfor i in 1 2; do\n  echo \$i\ndone\n$`)
	got := Convert([]byte(history), 12)
	if !want.Match(got) {
		t.Errorf("only lines before the first timestamp need one, got: %q", got)
	}
	if again := Convert(got, 12); string(again) != string(got) {
		t.Errorf("converting again should change nothing.\nFirst : %q\nSecond: %q", got, again)
	}
}
