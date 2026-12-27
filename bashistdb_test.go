package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain turns the test binary into bashistdb if a test asks for it.
func TestMain(m *testing.M) {
	if os.Getenv("TEST_BASHISTDB") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// bashistdb runs the program in a home directory of its own.
func bashistdb(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), "TEST_BASHISTDB=1", "HOME="+t.TempDir(), "USER=user",
		"BASHISTDB_REMOTE=", "BASHISTDB_LISTEN=", "BASHISTDB_PORT=", "BASHISTDB_KEY=")
	cmd.Stdin = strings.NewReader(stdin)
	var out, log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &log
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), log.String(), cmd.ProcessState.ExitCode()
}

func TestWhereMessagesGo(t *testing.T) {
	out, log, code := bashistdb(t, "", "-lastk", "5", "-topk", "5")
	if code != 1 || out != "" || !strings.HasPrefix(log, "incompatible options") {
		t.Errorf("wrong options should be an error on stderr, got exit code %d, stdout %.40q, stderr %.40q", code, out, log)
	}
	out, log, code = bashistdb(t, "", "-h")
	if code != 0 || log != "" || !strings.HasPrefix(out, "Usage of bashistdb.") {
		t.Errorf("help should go to stdout, got exit code %d, stdout %.40q, stderr %.40q", code, out, log)
	}
	out, log, code = bashistdb(t, "", "-V")
	if code != 0 || log != "" || !strings.HasPrefix(out, "bashistdb ") {
		t.Errorf("the version should go to stdout, got exit code %d, stdout %.40q, stderr %.40q", code, out, log)
	}
}

// This is what history prints in a terminal without HISTTIMEFORMAT.
func TestImportWithoutTimesFails(t *testing.T) {
	out, log, code := bashistdb(t, "    1  ls\n    2  make\n")
	if code != 1 || out != "" || !strings.Contains(log, "nothing was imported") || !strings.Contains(log, "bashistdb -init") {
		t.Errorf("it should fail and tell why, got exit code %d, stdout %q, stderr %q", code, out, log)
	}
	for name, history := range map[string]string{
		"nothing at all":        "",
		"an empty line":         "\n",
		"a line without a time": "garbage\n    1  2026-01-10T12:00:00+0000 ls\n",
	} {
		if out, log, code := bashistdb(t, history); code != 0 || out != "" || log != "" {
			t.Errorf("%s: there is nothing to complain about, got exit code %d, stdout %q, stderr %q", name, code, out, log)
		}
	}
}

func TestNegativeNumbersAreErrors(t *testing.T) {
	for _, option := range []string{"-lastk", "-tail", "-topk", "-A", "-B", "-C"} {
		out, log, code := bashistdb(t, "", option, "-2", "ls")
		if code != 1 || out != "" || !strings.Contains(log, "can not be negative") {
			t.Errorf("%s -2 should be an error, got exit code %d, stdout %.40q, stderr %.60q", option, code, out, log)
		}
	}
}
