// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
//      Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
//      Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
//      You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

/*
Testing configuration is difficult because it is meant to use flags, use non-flag command line arguments, use environment variables and settings
from a file. All these are almost impossible to test. Even more so since they overlap.

Thus we test parts of our code. In general we accept that the process below is correct:

1. Set default variables. Some are read from the environment.
2. If there is a configuration file, read it and update the variables it includes values for.

And we test the rest of the code that uses the variables and set flags to set the exported
set of variables.

It is important to test and use go coverage tool for this test. It will help you see
if the test passed from the codepaths you would expect.
*/

package configuration

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func resetFlags(args ...string) {
	os.Args = args
	// This is where magic happens. Think of it as resetting the flag package.
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)

	// These are used as actual flagvars
	database = "test.sqlite3"
	versionSet = false
	verbosity = 0
	user = "test"
	host = "test"
	serverSet = false
	remote = ""
	listen = ""
	port = ""
	passphrase = ""
	format = FORMAT_DEFAULT
	helpSet = false
	globalSet = false
	writeconfSet = false
	setupSet = false
	topk = 20
	lastk = 20
	localSet = false
	uniqueSet = false
	usersSet = false
	row = 0
	delRows = ""
	regexSet = false
	afterContent = 5
	beforeContent = 5
	content = 5
	session = ""
	workdirQuery = ""
	fuzzySet = false
	// Here we will store the non flag arguments //
	// These are not parsed from flags but we set them with flag.Visit
	userSet = false
	hostSet = false
	remoteSet = false
	topkSet = false
	lastkSet = false
	rowSet = false
	delRowsSet = false
	afterContentSet = false
	beforeContentSet = false
	contentSet = false
	sessionSet = false
	workdirSet = false
	// These are set with manual searches
	querySet = false
	stdinSet = false
	// Vars below can not be overriden by user
	confFile = "test.conf"
	foundConfFile = false

	// Exported variables
	Mode = 0
	Operation = 0
	Address = ""
	Database = ""
	Key = []byte{}
	User = ""
	Hostname = ""
	QParams = *new(QueryParams)
	OptionInQuery = ""
}

func TestParse(t *testing.T) {
	const (
		_  = iota
		OK // We expect test to pass
		ER // We expect test to return error
	)

	test := []struct {
		want   exportedVars
		expect int
		input  []string
		test   string
	}{
		{
			want: exportedVars{Mode: MODE_CLIENT, Operation: OP_QUERY, Address: "10.10.0.1:4000", Database: "test.sqlite", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-r", "10.10.0.1", "-p", "4000", "-db", "test.sqlite"},
			test:   "Test a simple demo in remote mode: ",
		},
		{
			want: exportedVars{Mode: MODE_CLIENT, Operation: OP_QUERY, Address: "[::1]:4000", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-r", "::1", "-p", "4000"},
			test:   "Test IPv6 server address: ",
		},
		{
			want: exportedVars{Mode: MODE_CLIENT, Operation: OP_QUERY, Address: "[::1]:25625", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-r", "[::1]"},
			test:   "Test bracketed IPv6 server address: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-lastk", "5", "-topk", "5"},
			test:   "Test topk and lastk incompatibility: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test1", Hostname: "test2",
				QParams: QueryParams{Type: QUERY_LASTK, User: "test1", Host: "test2", Format: FORMAT_JSON, Command: "%git%", Unique: true, Kappa: 5}},
			expect: OK,
			input:  []string{"cmd", "-U", "test1", "-host", "test2", "-lastk", "5", "-format", "json", "-unique", "git"},
			test:   "Test lastk and non flag local: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-tail", "5", "-topk", "5"},
			test:   "Test tail and topk incompatibility: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-U", "test1", "-host", "test2", "-lastk", "5", "-format", "json", "-unique", "-s", "git"},
			test:   "Test server and operation incompatibility: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-s", "-r", "localhost"},
			test:   "Test server and remote incompatibility: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-r", "localhost", "-row", "500", "-unique", "ls"},
			test:   "Test row - default query incompatibility: ",
		},
		{
			want: exportedVars{Mode: MODE_CLIENT, Operation: OP_QUERY, Address: "localhost:25625", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_ROW, User: "test", Host: "test", Format: FORMAT_BASH_HISTORY, Command: "%%", Unique: true, Kappa: 500}},
			expect: OK,
			input:  []string{"cmd", "-r", "localhost", "-row", "500", "-format", "restore", "-unique"},
			test:   "Test row query: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-r", "localhost", "-row", "500", "-format", "abadformat", "-unique"},
			test:   "Test non-existant format: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY, User: "%", Host: "%", Format: FORMAT_DEFAULT, Command: "%s%s%"}},
			expect: OK,
			input:  []string{"cmd", "-g", "s%s"},
			test:   "Test global flag: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY, User: "%", Host: "%", Format: FORMAT_DEFAULT, Command: "%s%s%"}},
			expect: OK,
			input:  []string{"cmd", "--global", "s%s"},
			test:   "Test long global flag: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_USERS, User: "%", Host: "%", Format: FORMAT_DEFAULT, Command: "%%", Unique: false, Kappa: 0}},
			expect: OK,
			input:  []string{"cmd", "--local", "-users"},
			test:   "Test users flag: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_USERS, User: "%", Host: "%", Format: FORMAT_DEFAULT, Command: "%git push%", Unique: false, Kappa: 0}},
			expect: OK,
			input:  []string{"cmd", "--local", "-users", "git", "push"},
			test:   "Test users flag with a query: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "someone", Hostname: "test",
				QParams: QueryParams{Type: QUERY_USERS, User: "someone", Host: "%", Format: FORMAT_DEFAULT, Command: "%git%", Unique: false, Kappa: 0}},
			expect: OK,
			input:  []string{"cmd", "--local", "-users", "-user", "someone", "git"},
			test:   "Test users flag with a user and a query: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: DELETE, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%", Rows: []int{1, 3, 4, 5, 9}}},
			expect: OK,
			input:  []string{"cmd", "-del", "1,3-5,9,3"},
			test:   "Test del flag: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-del", "1,3-5,9,f"},
			test:   "Test del flag with bad row ids: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-del", "1,3-5", "-row", "5"},
			test:   "Test del flag with non-compatible row flag: ",
		},
		{
			want:   exportedVars{Mode: MODE_HELP},
			expect: OK,
			input:  []string{"cmd", "-s", "-k", "pass", "-h"},
			test:   "Test help flag: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_FUZZY, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "git commit", Fuzzy: true, Kappa: 25}},
			expect: OK,
			input:  []string{"cmd", "-F", "git", "commit"},
			test:   "Test fuzzy search: ",
		},
		{
			want: exportedVars{Mode: MODE_LOCAL, Operation: OP_QUERY, Address: "", Database: "test.sqlite3", User: "test", Hostname: "test",
				QParams: QueryParams{Type: QUERY_FUZZY, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "git", Fuzzy: true, Kappa: 10}},
			expect: OK,
			input:  []string{"cmd", "-F", "-lastk", "10", "git"},
			test:   "Test fuzzy with lastk limit: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-F", "-topk", "5", "git"},
			test:   "Test fuzzy and topk incompatibility: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-F", "-R", "git"},
			test:   "Test fuzzy and regex incompatibility: ",
		},
		{
			expect: ER,
			input:  []string{"cmd", "-s"},
			test:   "Test server without a passphrase: ",
		},
		{
			want: exportedVars{Mode: MODE_SERVER, Operation: OP_QUERY, Address: ":25625", Database: "test.sqlite3", User: "test", Hostname: "test",
				Key:     []byte("pass"),
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-s", "-k", "pass"},
			test:   "Test server listens on all interfaces by default: ",
		},
		{
			want: exportedVars{Mode: MODE_SERVER, Operation: OP_QUERY, Address: "127.0.0.1:4000", Database: "test.sqlite", User: "test", Hostname: "test",
				Key:     []byte("pass"),
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-s", "-k", "pass", "-listen", "127.0.0.1", "-p", "4000", "-db", "test.sqlite"},
			test:   "Test listen address: ",
		},
		{
			want: exportedVars{Mode: MODE_SERVER, Operation: OP_QUERY, Address: "[::1]:25625", Database: "test.sqlite3", User: "test", Hostname: "test",
				Key:     []byte("pass"),
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-s", "-k", "pass", "-listen", "::1"},
			test:   "Test IPv6 listen address: ",
		},
		{
			want: exportedVars{Mode: MODE_SERVER, Operation: OP_QUERY, Address: "[::1]:25625", Database: "test.sqlite3", User: "test", Hostname: "test",
				Key:     []byte("pass"),
				QParams: QueryParams{Type: QUERY_DEMO, User: "test", Host: "test", Format: FORMAT_DEFAULT, Command: "%%"}},
			expect: OK,
			input:  []string{"cmd", "-s", "-k", "pass", "-listen", "[::1]"},
			test:   "Test bracketed IPv6 listen address: ",
		},
	}

	// Test remote override by server (remote set by env or conf file)
	resetFlags("cmd", "-s", "-k", "pass")
	remote = "localhost"
	if err := parse(); err != nil {
		t.Fatalf("Test remote override by server failed. %s", err.Error())
	}

	for _, v := range test {
		resetFlags(v.input...)
		err := parse()
		switch v.expect {
		case OK:
			if err != nil {
				t.Fatal(v.test + err.Error())
			}
			if err := compare(v.want); err != nil {
				t.Fatal(v.test + err.Error())
			}
		case ER:
			if err == nil {
				t.Fatal(v.test + "should not get error")
			}
		}
	}

	PrintHelp(io.Discard)

}

func TestParseReportsErrors(t *testing.T) {
	resetFlags("cmd", "-lastk", "5", "-topk", "5")
	Error = nil
	Parse()
	if Mode != MODE_ERROR || Error == nil {
		t.Errorf("bad flags should end in MODE_ERROR with a reason, got mode %d, error %v", Mode, Error)
	}
}

// Windows sets neither USER nor HOME.
func TestIdentityWithoutUnixVariables(t *testing.T) {
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "someone")
	if got := userName(); got != "someone" {
		t.Errorf("without USER the user name should come from USERNAME, got %q", got)
	}
	t.Setenv("USER", "joe")
	if got := userName(); got != "joe" {
		t.Errorf("USER should take precedence, got %q", got)
	}

	t.Setenv("HOME", "/somewhere")
	if got := HomeDir(); got != "/somewhere" {
		t.Errorf("HOME should take precedence, got %q", got)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("HOME", "")
		if got := HomeDir(); got == "" || got != os.Getenv("USERPROFILE") {
			t.Errorf("without HOME the home directory should be the user profile, got %q", got)
		}
	}
}

// Commands kept for one server must not end up at another, and one server may be
// upgraded while another is not.
func TestEachServerHasItsOwnFiles(t *testing.T) {
	seen := make(map[string]string)
	for _, server := range []string{"10.0.0.1", "10.0.0.2", "::1"} {
		resetFlags("cmd", "-r", server)
		if err := parse(); err != nil {
			t.Fatal(err)
		}
		if name := filepath.Base(Outbox); !strings.HasPrefix(name, ".bashistdb.outbox-") || strings.ContainsAny(name, ":[]") {
			t.Errorf("%q does not make a good file name", name)
		}
		for _, name := range []string{Outbox, Sealed} {
			if other, ok := seen[name]; ok {
				t.Errorf("%s and %s share the file %q", server, other, name)
			}
			seen[name] = server
		}
	}
}

func TestServerNeedsPassphrase(t *testing.T) {
	resetFlags("cmd", "-s")
	err := parse()
	if err == nil {
		t.Fatal("the server should refuse to run without a passphrase")
	}
	if !strings.Contains(err.Error(), "-key") {
		t.Errorf("the error should tell how to set a passphrase, got: %s", err)
	}

	resetFlags("cmd", "-r", "localhost")
	if err := parse(); err != nil {
		t.Errorf("a client may still leave the passphrase empty, got: %v", err)
	}
}

// Systems start services without USER. Only commands and queries need a user.
func TestServerNeedsNoUser(t *testing.T) {
	for _, tt := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"cmd", "-s", "-k", "pass"}, true},
		{[]string{"cmd", "-V"}, true},
		{[]string{"cmd", "ls"}, false},
		{[]string{"cmd", "-r", "localhost", "ls"}, false},
	} {
		resetFlags(tt.args...)
		user, host = "", ""
		if err := parse(); (err == nil) != tt.ok {
			t.Errorf("%v without a user, should it work: %v, got: %v", tt.args, tt.ok, err)
		}
	}
}

func TestServerModeLogsInfoByDefault(t *testing.T) {
	resetFlags("cmd", "-s", "-k", "pass")
	if err := parse(); err != nil {
		t.Fatal(err)
	}
	if verbosity != 1 {
		t.Errorf("server mode should raise verbosity to 1, got %d", verbosity)
	}
	if Log.Info.Writer() != os.Stderr {
		t.Error("server mode should log at info level unless asked to be quiet")
	}
}

func TestNegativeVerbosityStaysSilent(t *testing.T) {
	resetFlags("cmd", "-v", "-1")
	if err := parse(); err != nil {
		t.Fatal(err)
	}
	if verbosity != 0 {
		t.Errorf("a negative verbosity level should be treated as 0, got %d", verbosity)
	}
	if Log.Info.Writer() != io.Discard {
		t.Error("a negative verbosity level should not turn logging on")
	}
}

// A mistyped flag prints the usage; the passphrase must not come with it.
func TestUsageHidesPassphrase(t *testing.T) {
	resetFlags("cmd")
	passphrase = "s3cret-pass"
	setParseFlags()

	var usage bytes.Buffer
	flag.CommandLine.SetOutput(&usage)
	flag.PrintDefaults()

	if strings.Contains(usage.String(), "s3cret-pass") {
		t.Errorf("the usage text should not show the passphrase, got:\n%s", usage.String())
	}
	if passphrase != "s3cret-pass" {
		t.Errorf("the passphrase set by the environment or the file should stay in use, got %q", passphrase)
	}
}

// Process supervisors and ssh start programs with a pipe as stdin.
func TestServerIgnoresPipedStdin(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = stdin
		_ = r.Close()
		_ = w.Close()
	})

	resetFlags("cmd", "-s", "-k", "pass")
	if err := parse(); err != nil {
		t.Errorf("the server should start with a pipe as stdin, got: %v", err)
	}
}

type exportedVars struct {
	Mode      int         // Mode of operation (local, server, client, etc)
	Operation int         // function (read, restore, et)
	Address   string      // Address is the remote server's address for client mode or server's address for server mode
	Database  string      // Database is the filename of the sqlite database
	Key       []byte      // Key it the user passphrase to generate keys for net comms
	User      string      // User is the username detected or explicitly set
	Hostname  string      // Hostname is the hostname detected or explicitly set
	QParams   QueryParams // Parameters to query
}

func compare(v exportedVars) error {
	s := ""
	if Mode != v.Mode {
		s += fmt.Sprintf("Mode wrong. Wanted %d, got %d.\n", v.Mode, Mode)
	}
	if Operation != v.Operation {
		s += fmt.Sprintf("Operation wrong. Wanted %d, got %d.\n", v.Operation, Operation)
	}
	if Address != v.Address {
		s += fmt.Sprintf("Address wrong. Wanted %s, got %s.\n", v.Address, Address)
	}
	if Database != v.Database {
		s += fmt.Sprintf("Database wrong. Wanted %s, got %s.\n", v.Database, Database)
	}
	if string(Key) != string(v.Key) {
		s += fmt.Sprintf("Key wrong. Wanted %s, got %s.\n", string(v.Key), string(Key))
	}
	if User != v.User {
		s += fmt.Sprintf("User wrong. Wanted %s, got %s.\n", v.User, User)
	}
	if Hostname != v.Hostname {
		s += fmt.Sprintf("Hostname wrong. Wanted %s, got %s.\n", v.Hostname, Hostname)
	}

	if QParams.Type != v.QParams.Type {
		s += fmt.Sprintf("QParams.Type wrong. Wanted %s, got %s.\n", v.QParams.Type, QParams.Type)
	}
	if QParams.Kappa != v.QParams.Kappa {
		s += fmt.Sprintf("QParams.Kappa wrong. Wanted %d, got %d.\n", v.QParams.Kappa, QParams.Kappa)
	}
	if QParams.User != v.QParams.User {
		s += fmt.Sprintf("QParams.User wrong. Wanted %s, got %s.\n", v.QParams.User, QParams.User)
	}
	if QParams.Host != v.QParams.Host {
		s += fmt.Sprintf("QParams.Host wrong. Wanted %s, got %s.\n", v.QParams.Host, QParams.Host)
	}

	if QParams.Format != v.QParams.Format {
		s += fmt.Sprintf("QParams.Format wrong. Wanted %s, got %s.\n", v.QParams.Format, QParams.Format)
	}
	if QParams.Command != v.QParams.Command {
		s += fmt.Sprintf("QParams.Command wrong. Wanted %s, got %s.\n", v.QParams.Command, QParams.Command)
	}
	if QParams.Unique != v.QParams.Unique {
		s += fmt.Sprintf("QParams.Unique wrong. Wanted %v, got %v.\n", v.QParams.Unique, QParams.Unique)
	}
	if !compareIntSlice(QParams.Rows, v.QParams.Rows) {
		s += fmt.Sprintf("QParams.Rows wrong. Wanted %v, got %v.\n", v.QParams.Rows, QParams.Rows)
	}
	if QParams.Fuzzy != v.QParams.Fuzzy {
		s += fmt.Sprintf("QParams.Fuzzy wrong. Wanted %v, got %v.\n", v.QParams.Fuzzy, QParams.Fuzzy)
	}

	if s != "" {
		return errors.New(s)
	}
	return nil
}

// The system may have an underscore in a name, while for -user and -host it is a wildcard.
func TestOnlyFlagsArePatterns(t *testing.T) {
	for _, tt := range []struct {
		args       string
		user, host bool // Whether they are literal
	}{
		{"ls", true, true},
		{"-lastk 5", true, true},
		{"-U test ls", false, true},
		{"-host te_t ls", true, false},
		{"-g ls", false, false},
		{"-users", false, false},
		{"-users -user te%", false, false},
	} {
		resetFlags(append([]string{"cmd"}, strings.Fields(tt.args)...)...)
		if err := parse(); err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		if QParams.LiteralUser != tt.user || QParams.LiteralHost != tt.host {
			t.Errorf("%q: user %q should be literal: %v, host %q: %v", tt.args, QParams.User, tt.user, QParams.Host, tt.host)
		}
	}
}
