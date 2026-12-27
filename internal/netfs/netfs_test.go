package netfs

import (
	"path/filepath"
	"testing"
)

func TestTemporaryFilesAreLocal(t *testing.T) {
	dir := t.TempDir()
	if Remote(dir) {
		t.Skip("the directory for temporary files is on a network file system")
	}
	if Remote(filepath.Join(dir, "missing")) {
		t.Error("a missing file should not count as remote")
	}
}
