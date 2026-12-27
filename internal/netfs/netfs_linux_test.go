package netfs

import (
	"os"
	"strings"
	"testing"
)

// It goes through the file systems that are mounted where the test runs.
func TestRemoteKnowsMountedFileSystems(t *testing.T) {
	mounts, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		t.Skip(err)
	}
	remote := map[string]bool{
		"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "9p": true, "ceph": true,
		"ext4": false, "xfs": false, "btrfs": false, "tmpfs": false, "overlay": false,
	}
	at := make(map[string]string) // If there are several at the same place, the last one counts.
	for line := range strings.Lines(string(mounts)) {
		if f := strings.Fields(line); len(f) > 2 && !strings.Contains(f[1], `\`) {
			at[f[1]] = f[2]
		}
	}
	for dir, kind := range at {
		want, ok := remote[kind]
		if _, err := os.Stat(dir); !ok || err != nil {
			continue
		}
		if got := Remote(dir); got != want {
			t.Errorf("%s is %s, wanted %v, got %v", dir, kind, want, got)
		}
		t.Logf("%s is %s", dir, kind)
	}
}
