package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/llog"
)

func TestApplyIdempotent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	conf.Log = llog.New(llog.SILENT)
	log = conf.Log

	bashrc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(bashrc, []byte("# existing config\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := Apply(false); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if err := Apply(false); err != nil {
		t.Fatalf("second Apply failed: %v", err)
	}

	data, err := os.ReadFile(bashrc)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(data), bashrcMarker); count != 1 {
		t.Errorf("expected bashistdb block once in .bashrc, got %d:\n%s", count, string(data))
	}
}
