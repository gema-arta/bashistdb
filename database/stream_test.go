package database

import (
	"bufio"
	"runtime"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// heapWatcher takes note of the memory in use once it has seen a number of bytes.
type heapWatcher struct {
	seen, at int
	inUse    uint64
}

func (w *heapWatcher) Write(p []byte) (int, error) {
	w.seen += len(p)
	if w.inUse == 0 && w.seen >= w.at {
		w.inUse = heapInUse()
	}
	return len(p), nil
}

func heapInUse() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The whole history of a few years does not have to fit in memory to be printed.
func TestQueryWritesWhileItReads(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	fill(t, db, 30000, false)
	const size = 3 << 20 // The result has over 4 MiB.

	before := heapInUse()
	w := &heapWatcher{at: size}
	out := bufio.NewWriter(w)
	if err := db.WriteQuery(out, conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_JSON}); err != nil {
		t.Fatal(err)
	}
	if w.inUse == 0 {
		t.Fatalf("the result should have over %d bytes, got %d", size, w.seen)
	}
	if used := int64(w.inUse) - int64(before); used > size/4 {
		t.Errorf("a query should not hold on to what it has written; after %d KiB it used %d KiB", size>>10, used>>10)
	}
}
