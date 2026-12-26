package setup

import (
	"os"
	"os/exec"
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

// Our command joins whatever the user already has in PROMPT_COMMAND.
func TestPromptCommandStaysValid(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("needs bash")
	}
	bashrc := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(bashrc, []byte(appendLines), 0600); err != nil {
		t.Fatal(err)
	}

	const script = `PROMPT_COMMAND=$1; . "$2"; bash -n -c "$PROMPT_COMMAND" && printf %s "$PROMPT_COMMAND"`
	for _, existing := range []string{"", "true", "true;", "true; ", "true &"} {
		out, err := exec.Command(bash, "--norc", "-c", script, "bash", existing, bashrc).CombinedOutput()
		if err != nil {
			t.Errorf("PROMPT_COMMAND %q should stay valid with our command added: %v\n%s", existing, err, out)
			continue
		}
		if got := string(out); !strings.HasPrefix(got, existing) || !strings.Contains(got, "BASHISTDB_PID=$$") {
			t.Errorf("PROMPT_COMMAND should hold %q and our command, got %q", existing, got)
		}
	}
}
