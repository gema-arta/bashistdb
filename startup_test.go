package main

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"testing"
)

// The prompt starts bashistdb after every command, so packages should not
// prepare at the start what most runs do not need, such as regular expressions.
func TestPackagesDoLittleAtStart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the limit is for Linux; other systems allocate more to read the settings")
	}
	cmd := exec.Command(os.Args[0], "-V")
	// Not the environment of the test: Go allocates more to read a larger one.
	cmd.Env = []string{"TEST_BASHISTDB=1", "USER=test", "HOME=" + t.TempDir(), "GODEBUG=inittrace=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	inits := regexp.MustCompile(`(?m)^init (\S+) .* (\d+) allocs$`).FindAllStringSubmatch(string(out), -1)
	if len(inits) == 0 {
		t.Fatalf("there should be a trace, got: %s", out)
	}
	for _, init := range inits {
		if allocs, _ := strconv.Atoi(init[2]); regexp.MustCompile(`andmarios/bashistdb`).MatchString(init[1]) && allocs > 40 {
			t.Errorf("%s allocates memory %d times at the start", init[1], allocs)
		}
	}
}
