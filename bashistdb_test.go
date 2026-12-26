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
