package setup

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/llog"
)

func findBash(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" { // There it is the one of WSL, which has other paths.
		t.Skip("needs bash")
	}
	return bash
}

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
	bash := findBash(t)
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
		if got := string(out); !strings.HasSuffix(got, existing) || !strings.Contains(got, "BASHISTDB_PID=") {
			t.Errorf("PROMPT_COMMAND should hold %q and our command, got %q", existing, got)
		}
	}
}

// setHome points HOME to an empty directory and returns the paths of .bashrc and .bash_history in it.
func setHome(t *testing.T) (bashrc, history string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	original := conf.Log
	conf.Log = llog.New(llog.SILENT)
	conf.Log.SetOutput(io.Discard)
	t.Cleanup(func() { conf.Log = original })
	return filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_history")
}

func TestApplyWithoutHistoryFile(t *testing.T) {
	bashrc, history := setHome(t)

	if err := Apply(true); err != nil {
		t.Errorf("a new account has no history to convert, which is fine, got: %v", err)
	}
	if data, _ := os.ReadFile(bashrc); !strings.Contains(string(data), bashrcMarker) {
		t.Errorf(".bashrc should be set up, got: %q", data)
	}
	if _, err := os.Stat(history); err == nil {
		t.Error("no history file should be made up")
	}
}

// A terminal that is open during the setup adds its commands to the history
// without times, unless it reads .bashrc before it closes. Bash then takes them
// all for a part of the last command that has a time.
func TestApplyTellsWhatToDoInOpenTerminals(t *testing.T) {
	setHome(t)
	var out bytes.Buffer
	conf.Log = llog.New(llog.SILENT) // It still says what the user has to know.
	conf.Log.SetOutput(&out)

	if err := Apply(true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), openTerminals+"\n") || !strings.Contains(openTerminals, "source ~/.bashrc") {
		t.Errorf("the setup should end with what to do in open terminals, got %q", out.String())
	}

	out.Reset()
	if err := Apply(true); err != nil {
		t.Fatal(err)
	}
	if out.Len() > 0 {
		t.Errorf("there should be nothing to do if nothing changed, got %q", out.String())
	}
}

func TestApplyKeepsACopyOfTheHistory(t *testing.T) {
	_, history := setHome(t)
	const original = "ls\npwd\n"
	if err := os.WriteFile(history, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // The second run has nothing to change and nothing to copy.
		if err := Apply(true); err != nil {
			t.Fatal(err)
		}
	}

	if data, _ := os.ReadFile(history); string(data) == original {
		t.Error("the history should have timestamps now")
	}
	copies, err := filepath.Glob(history + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(copies) != 1 {
		t.Fatalf("there should be one copy of the original history, got %v", copies)
	}
	if data, _ := os.ReadFile(copies[0]); string(data) != original {
		t.Errorf("the copy should hold the original history, got %q", data)
	}
	if runtime.GOOS == "windows" {
		return // It has no such permissions.
	}
	if info, err := os.Stat(copies[0]); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("the copy should be accessible by its owner only, got %v, %v", info.Mode(), err)
	}
}

func TestApplyAfterUnterminatedLastLine(t *testing.T) {
	bashrc, _ := setHome(t)
	if err := os.WriteFile(bashrc, []byte("alias ll='ls -l'"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Apply(false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(bashrc); !strings.HasPrefix(string(data), "alias ll='ls -l'\nexport ") {
		t.Errorf("our lines should start on a line of their own, got: %q", data)
	}
}

// The prompt comes after the command, which may have changed the directory.
func TestPromptCommandTellsWhereTheCommandRan(t *testing.T) {
	bash := findBash(t)
	dir := t.TempDir()
	bashrc := filepath.Join(dir, "bashrc")
	if err := os.WriteFile(bashrc, []byte(appendLines), 0600); err != nil {
		t.Fatal(err)
	}

	const script = `
history() { echo "$CMD"; }
bashistdb() { echo "$CMD: ${BASHISTDB_CWD##*/} ${BASHISTDB_PID:+pid}"; }
PROMPT_COMMAND=
. "$1"
prompt() { CMD=$1; eval "$PROMPT_COMMAND"; sleep 0.1; }
mkdir -p "$2/top/sub"; cd "$2/top"
prompt old
prompt first
cd sub; prompt cd
prompt second`
	out, err := exec.Command(bash, "--norc", "-c", script, "bash", bashrc, dir).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// The first prompt shows the last command of the history file, of another terminal.
	if want := "old:  \nfirst: top pid\ncd: top pid\nsecond: sub pid\n"; string(out) != want {
		t.Errorf("each command should come with the directory and the shell where it ran, if known.\nWanted: %q\nGot   : %q", want, out)
	}
}

// An empty line adds nothing to the history, so there is nothing to send.
func TestPromptCommandSendsEachCommandOnce(t *testing.T) {
	bash := findBash(t)
	bashrc := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(bashrc, []byte(appendLines), 0600); err != nil {
		t.Fatal(err)
	}

	const script = `
history() { [ -z "$N" ] || printf '%s  %s\n' "$N" "$CMD"; }
bashistdb() { cat; }
PROMPT_COMMAND=
. "$1"
set -u
prompt() { eval "$PROMPT_COMMAND"; sleep 0.1; }
N=; prompt
N=1 CMD='ls "*" $HOME %s'; prompt; prompt; prompt
N=2; prompt
N=3 CMD=$'for i in 1 2\ndo echo $i; done'; prompt; prompt`
	out, err := exec.Command(bash, "--norc", "-c", script, "bash", bashrc).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	const want = "1  ls \"*\" $HOME %s\n2  ls \"*\" $HOME %s\n3  for i in 1 2\ndo echo $i; done\n"
	if string(out) != want {
		t.Errorf("each command should be sent as it is, and once.\nWanted: %q\nGot   : %q", want, out)
	}
}

func TestPromptCommandKeepsTheExitCode(t *testing.T) {
	bash := findBash(t)
	bashrc := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(bashrc, []byte(appendLines), 0600); err != nil {
		t.Fatal(err)
	}
	const script = `
history() { echo "$RANDOM"; }
bashistdb() { cat >/dev/null; }
PROMPT_COMMAND=
. "$1"
PROMPT_COMMAND="$PROMPT_COMMAND"$'\n''echo $?'
trap 'echo trapped' ERR
set -e
for code in 0 1 130 0; do (exit $code) && :; eval "$PROMPT_COMMAND"; done`
	out, err := exec.Command(bash, "--norc", "-c", script, "bash", bashrc).CombinedOutput()
	if want := "0\n1\n130\n0\n"; err != nil || string(out) != want {
		t.Errorf("what comes after us should see the exit code of the command, and nobody a new failure.\nWanted: %q\nGot   : %q, %v", want, out, err)
	}
}

// Other commands of the prompt have exit codes too, so ours has to come first.
func TestPromptCommandTellsHowTheCommandEnded(t *testing.T) {
	bash := findBash(t)
	bashrc := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(bashrc, []byte(appendLines), 0600); err != nil {
		t.Fatal(err)
	}
	const script = `
history() { echo "$CMD"; }
bashistdb() { echo "$CMD: $BASHISTDB_EXIT"; }
PROMPT_COMMAND=true
. "$1"
prompt() { CMD=$1; (exit $2); eval "$PROMPT_COMMAND"; sleep 0.1; }
prompt old 3
prompt good 0
prompt bad 2`
	out, err := exec.Command(bash, "--norc", "-c", script, "bash", bashrc).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// The first prompt shows the last command of the history file, of another terminal.
	if want := "old: \ngood: 0\nbad: 2\n"; string(out) != want {
		t.Errorf("each command should come with its exit code, if known.\nWanted: %q\nGot   : %q", want, out)
	}
}
