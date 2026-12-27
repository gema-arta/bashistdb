package configuration

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsTerminal(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	if isTerminal(file) || isTerminal(w) {
		t.Error("a file and a pipe are no terminals")
	}

	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("needs /dev/ptmx")
	}
	defer func() { _ = terminal.Close() }()
	if !isTerminal(terminal) {
		t.Error("this is a terminal")
	}
}

func TestRecentIsAFormat(t *testing.T) {
	if !availableFormats[FORMAT_RECENT] {
		t.Error("-f should accept it")
	}
}
