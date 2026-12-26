package timestamp

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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

func TestUpdateKeepsACopy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history")
	const original = "ls\npwd\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	backup, err := Update(file, 12)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(backup); err != nil || string(data) != original {
		t.Errorf("the copy should hold the original history, got %q, %v", data, err)
	}
	if data, _ := os.ReadFile(file); string(data) == original {
		t.Error("the history should have timestamps now")
	}
	if backup, err := Update(file, 12); backup != "" || err != nil {
		t.Errorf("there is nothing to change the second time, got a copy at %q, %v", backup, err)
	}
}

func TestUpdateReportsFailure(t *testing.T) {
	if _, err := Update(filepath.Join(t.TempDir(), "nothing"), 12); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that does not exist should be an error, got: %v", err)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // Permissions do not stop us there.
	}
	file := filepath.Join(t.TempDir(), "history")
	if err := os.WriteFile(file, []byte("ls\n"), 0400); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(file, 12); err == nil {
		t.Error("a file that can not be written should be an error")
	}
}
