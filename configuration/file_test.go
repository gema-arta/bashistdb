package configuration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteConfFileValidJSON(t *testing.T) {
	// Save originals
	origConfFile := confFile
	origDatabase := Database
	origRemote := remote
	origListen := listen
	origPort := port
	origKey := Key

	// Use a temp file
	f, err := os.CreateTemp("", "bashistdb-conf-test-*.json")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	confFile = tmpPath
	Database = filepath.Join(t.TempDir(), "test.db") // Is absolute on any system.
	remote = "10.0.0.1"
	listen = "127.0.0.1"
	port = "25625"
	Key = []byte("test-key")

	defer func() {
		confFile = origConfFile
		Database = origDatabase
		remote = origRemote
		listen = origListen
		port = origPort
		Key = origKey
	}()

	if err := writeConfFile(); err != nil {
		t.Fatal("writeConfFile failed:", err)
	}

	// Read it back and verify it's valid JSON
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatal("could not read conf file:", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("writeConfFile produced invalid JSON: %v\nContent: %s", err, string(data))
	}

	// Verify round-trip: values should match
	if v, ok := parsed["database"]; !ok || v != Database {
		t.Fatalf("database field wrong, got: %v", parsed["database"])
	}
	if v, ok := parsed["remote"]; !ok || v != "10.0.0.1" {
		t.Fatalf("remote field wrong, got: %v", parsed["remote"])
	}
	if v, ok := parsed["port"]; !ok || v != "25625" {
		t.Fatalf("port field wrong, got: %v", parsed["port"])
	}
	if v, ok := parsed["key"]; !ok || v != "test-key" {
		t.Fatalf("key field wrong, got: %v", parsed["key"])
	}
	if v, ok := parsed["listen"]; !ok || v != "127.0.0.1" {
		t.Fatalf("listen field wrong, got: %v", parsed["listen"])
	}
}

func TestReadConfFileSetsListen(t *testing.T) {
	origConfFile, origRemote, origListen, origFound := confFile, remote, listen, foundConfFile
	defer func() { confFile, remote, listen, foundConfFile = origConfFile, origRemote, origListen, origFound }()

	f, err := os.CreateTemp("", "bashistdb-conf-test-*.json")
	if err != nil {
		t.Fatal(err)
	}
	path := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(path) }()
	confFile = path

	if err := os.WriteFile(path, []byte(`{"remote": "10.0.0.9", "listen": "127.0.0.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	remote, listen = "", ""
	if err := readConfFile(); err != nil {
		t.Fatal("readConfFile failed:", err)
	}
	if listen != "127.0.0.1" || remote != "10.0.0.9" {
		t.Errorf("listen and remote should come from the file, got listen=%q remote=%q", listen, remote)
	}

	// An empty value in the file leaves the setting alone.
	if err := os.WriteFile(path, []byte(`{"listen": ""}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := readConfFile(); err != nil {
		t.Fatal("readConfFile failed:", err)
	}
	if listen != "127.0.0.1" {
		t.Errorf("an empty listen in the file should change nothing, got %q", listen)
	}
}

func TestWriteConfFileSpecialChars(t *testing.T) {
	origConfFile := confFile
	origDatabase := Database
	origRemote := remote
	origListen := listen
	origPort := port
	origKey := Key

	f, err := os.CreateTemp("", "bashistdb-conf-test-*.json")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	confFile = tmpPath
	Database = filepath.Join(t.TempDir(), `path with "quotes" and \backslash`)
	remote = ""
	port = "25625"
	Key = []byte(`pass"word`)

	defer func() {
		confFile = origConfFile
		Database = origDatabase
		remote = origRemote
		listen = origListen
		port = origPort
		Key = origKey
	}()

	if err := writeConfFile(); err != nil {
		t.Fatal("writeConfFile failed:", err)
	}

	data, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatal("could not read conf file:", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("writeConfFile produced invalid JSON with special chars: %v\nContent: %s", err, string(data))
	}

	if parsed["database"] != Database {
		t.Fatalf("database didn't round-trip. Want %q, got %q", Database, parsed["database"])
	}
	if parsed["key"] != string(Key) {
		t.Fatalf("key didn't round-trip. Want %q, got %q", string(Key), parsed["key"])
	}
}

// saved sets the given database and key, writes the configuration file and returns the database in it.
func saved(t *testing.T, file, database, key string) string {
	t.Helper()
	origConfFile, origDatabase, origKey := confFile, Database, Key
	defer func() { confFile, Database, Key = origConfFile, origDatabase, origKey }()
	confFile, Database, Key = file, database, []byte(key)
	if err := writeConfFile(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var got exportFields
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got.Database
}

// The prompt runs in any directory, but the history belongs in one database.
func TestSavedDatabaseDoesNotDependOnTheDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "test.conf")
	for database, want := range map[string]string{
		"my.sqlite3":                     filepath.Join(dir, "my.sqlite3"),
		"../my.sqlite3":                  filepath.Join(filepath.Dir(dir), "my.sqlite3"),
		filepath.Join(dir, "my.sqlite3"): filepath.Join(dir, "my.sqlite3"),
		":memory:":                       ":memory:",
		"file:my.sqlite3?mode=ro":        "file:my.sqlite3?mode=ro",
	} {
		if got := saved(t, file, database, ""); got != want {
			t.Errorf("%s should be saved as %s, got %s", database, want, got)
		}
	}
}

// The file may exist already, written by hand, and now it gets a passphrase.
func TestConfFileBecomesPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permissions")
	}
	file := filepath.Join(t.TempDir(), "test.conf")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil { // Regardless of the umask
		t.Fatal(err)
	}
	saved(t, file, "my.sqlite3", "secret")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("the file with the passphrase should be accessible by its owner only, got %v, %v", info.Mode(), err)
	}
}
