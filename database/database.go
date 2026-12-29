// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
// 	Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// 	Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// 	You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

/*
Package database handles a SQLite3 database and access methods for the
specific needs of bashistdb.
*/
package database

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/internal/lazyregexp"
	"github.com/andmarios/bashistdb/internal/netfs"
	"github.com/mattn/go-sqlite3"
)

// Golang's RFC3339 does not comply with all RFC3339 representations
const RFC3339alt = "2006-01-02T15:04:05-0700"

// VERSION is the database's schema supported version.
// If your database is older it will be automatically migrated.
// If it is newer you have to update your bashistdb copy.
const VERSION = "4"

// A Database holds a bashistdb database.
type Database struct {
	*sql.DB
	statements
}

type statements struct {
	insert *sql.Stmt
}

// NewWithPath creates a new Database using the given path instead of conf.Database.
// The client keeps undelivered commands in such a database, and tests use it too.
func NewWithPath(path string) (Database, error) {
	return open(path)
}

// busyTimeout is how long to wait for other processes to release the database.
const busyTimeout = 5 * time.Second

func sqliteDSN(path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	// Commands may be deleted for the secrets in them. SQLite would only mark
	// their place in the file as free; secure_delete overwrites it.
	return fmt.Sprintf("%s%s_busy_timeout=%d&_secure_delete=on", path, sep, busyTimeout.Milliseconds())
}

// onNetwork tells whether a file is on a network file system. Tests replace it.
var onNetwork = netfs.Remote

// setJournal chooses how SQLite protects the database while it writes, which the
// file then remembers. SQLite ignores the busy timeout for the switch and fails
// at once if another process has the database open, so the waiting happens here.
func setJournal(db *sql.DB, mode string) error {
	deadline := time.Now().Add(busyTimeout)
	for {
		_, err := db.Exec(`PRAGMA journal_mode=` + mode)
		var driverErr sqlite3.Error
		if !errors.As(err, &driverErr) || driverErr.Code != sqlite3.ErrBusy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// createPrivate creates the database file, unless it exists, for its owner only:
// history holds secrets now and then, while SQLite would go by the umask. The
// -wal and -shm files get their permissions from the database file.
func createPrivate(path string) error {
	if path == ":memory:" || isURI(path) {
		return nil
	}
	path, _, _ = strings.Cut(path, "?") // What follows are options for SQLite.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// isURI tells whether SQLite takes the path for a URI: https://www.sqlite.org/uri.html
func isURI(path string) bool {
	return strings.HasPrefix(path, "file:")
}

// closeToOthers makes the database file accessible to its owner only and tells
// whether it was not before.
func closeToOthers(file string) (changed bool, err error) {
	if file == "" || runtime.GOOS == "windows" { // In memory, or without such permissions
		return false, nil
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm()&0077 == 0 {
		return false, err
	}
	return true, os.Chmod(file, info.Mode().Perm()&^0077)
}

// New returns a new Database instance. It gets the filename for the
// database from the configuration package. A database without a schema gets
// one. An existing one is migrated if it has an older schema version than
// current.
func New() (Database, error) {
	return open(conf.Database)
}

func open(path string) (Database, error) {
	if err := createPrivate(path); err != nil {
		return Database{}, err
	}
	// SQLite3 provides concurrency in the library level, thus we don't
	// need to implement locking. The busy timeout and, where it works, WAL mode
	// help concurrent shells and server handlers avoid SQLITE_BUSY errors.
	db, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		return Database{}, err
	}
	if err := prepare(db, isURI(path)); err != nil {
		_ = db.Close()
		return Database{}, err
	}
	// Prepare various statements that may be used frequently.
	insert, err := db.Prepare("INSERT INTO history(user, host, command, datetime, shellpid, workdir, utcoffset, exitcode) VALUES(?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		_ = db.Close()
		return Database{}, err
	}
	return Database{db, statements{insert}}, nil
}

// prepare gives a database the current schema, whatever state it is in.
func prepare(db *sql.DB, uri bool) error {
	// SQLite knows best which file a URI means. It has created it by now.
	var file string
	if err := db.QueryRow(`SELECT coalesce(file, '') FROM pragma_database_list WHERE name='main'`).Scan(&file); err != nil {
		return err
	}
	// Whether the file exists says little: it may be empty, or another
	// process may be creating it right now. The schema does.
	var objects int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master`).Scan(&objects); err != nil {
		return err
	}
	isNew, isOld := objects == 0, false // Old is from before version 3
	if !isNew {
		version, err := schemaVersion(db)
		if err != nil {
			return err
		}
		isOld = slices.Contains([]string{"1", "2", "2.1", "2.2"}, version)
	}

	// Old versions left it to the umask who may read the database. This is put
	// right once, with the upgrade; what the owner decides later is not touched.
	// It has to happen before SQLite creates the -wal file.
	if isOld || isNew && uri {
		changed, err := closeToOthers(file)
		if err != nil {
			conf.Log.Info.Println("Could not close the database to other users:", err)
		} else if changed && isOld {
			conf.Log.Printf("Other users could access %s. From now on only you can.", file)
		}
	}
	// With write-ahead logging readers and writers do not wait for each other.
	// They share memory for that, which two computers can not do; they would
	// damage the database: https://www.sqlite.org/wal.html. A file on a network
	// file system is a local one to the computer that shares it. So that the two
	// do not keep switching, only new and old databases get the logging.
	var err error
	if file != "" && onNetwork(file) {
		err = setJournal(db, "DELETE")
	} else if isNew || isOld {
		err = setJournal(db, "WAL")
	}
	if err != nil {
		return err
	}
	if isNew {
		conf.Log.Info.Println("New database. Creating tables.")
		return initDB(db)
	}
	conf.Log.Info.Println("Database file found.")
	return migrate(db)
}

// initDB creates the schema of a new database. SQLite compares datetimes as
// text, thus history.datetime is always in UTC; utcoffset holds the seconds east
// of UTC that were in effect where the command ran. history.exitcode is NULL if
// nobody knows it.
//
// Several processes may do it at once for the same file, so every statement is
// safe to repeat and all of them take effect together.
func initDB(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt := `
CREATE TABLE IF NOT EXISTS history (
    user      TEXT,
    host      TEXT,
    command   TEXT,
    datetime  DATETIME,
    shellpid  TEXT DEFAULT '',
    workdir   TEXT DEFAULT '',
    utcoffset INTEGER DEFAULT 0,
    exitcode  INTEGER,
    PRIMARY KEY (user, host, command, datetime)
);
CREATE INDEX IF NOT EXISTS HistoryDatetimeIdx ON history(datetime);

CREATE TABLE IF NOT EXISTS admin (
    key   TEXT PRIMARY KEY,
    value TEXT
 );

CREATE TABLE IF NOT EXISTS connlog (
    datetime TEXT PRIMARY KEY,
    remote   TEXT
 );

CREATE TABLE IF NOT EXISTS rlookup (
    ip      TEXT PRIMARY KEY,
    reverse TEXT
     );

CREATE VIEW IF NOT EXISTS connections AS
    SELECT datetime, remote, reverse
    FROM connlog AS c
        LEFT JOIN rlookup AS r
        ON c.remote=r.ip;`

	if _, err := tx.Exec(stmt); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO admin VALUES ("version", ?)`, VERSION); err != nil {
		return err
	}
	return tx.Commit()
}

// A parseline parses history output lines of the following format:
//
//	LINENUM RFC3339_DATETIME COMMAND
var parseLine = lazyregexp.New(`^ *([0-9]+)\*? *([0-9T:+-]{24}) *(.*)`)

// A parseExportLine parses export formatted output from older versions:
//
//	USER HOSTNAME RFC3339_DATETIME COMMAND
var parseExportLine = lazyregexp.New(`^(\S+) (\S+) +([0-9T:+-]{24}) *(.*)`)

// A parseExportLineExt parses extended export format with PID and URL-encoded CWD:
//
//	USER HOSTNAME PID URL_ENCODED_CWD RFC3339_DATETIME COMMAND
var parseExportLineExt = lazyregexp.New(`^(\S+) (\S+) +(\d+) +(\S+) +([0-9T:+-]{24}) +(.*)`)

// A parseExportLineEsc parses export entries that have all fields but the
// datetime percent-encoded. Any of these fields may be empty. The exit code
// comes right after the first percent sign, if it is known:
//
//	%EXITCODE USER HOSTNAME PID CWD RFC3339_DATETIME COMMAND
var parseExportLineEsc = lazyregexp.New(`^%([0-9]*) (\S*) (\S*) (\S*) (\S*) ([0-9T:+-]{24}) (\S*)$`)

// Kinds of input lines
const (
	otherLine   = iota // Starts no entry; it may belong to a command that spans several lines
	historyLine        // Starts an entry of the history command, which only has a time and a command
	exportLine         // Is an entry of the export format
)

// parseEntry parses a line of input, given without its newline.
func parseEntry(line string) (e entry, kind int) {
	var datetime string
	var err error
	if args := parseLine().FindStringSubmatch(line); args != nil {
		kind, datetime = historyLine, args[2]
		e.number, _ = strconv.Atoi(args[1])
		e.command = args[3]
	} else if args := parseExportLineEsc().FindStringSubmatch(line); args != nil {
		kind, datetime = exportLine, args[6]
		e.exitcode = args[1]
		for i, field := range map[int]*string{2: &e.user, 3: &e.host, 4: &e.shellpid, 5: &e.workdir, 7: &e.command} {
			if *field, err = url.PathUnescape(args[i]); err != nil {
				return entry{}, otherLine // Damaged
			}
		}
	} else if args := parseExportLineExt().FindStringSubmatch(line); args != nil {
		kind, datetime = exportLine, args[5]
		e.user, e.host, e.shellpid, e.command = args[1], args[2], args[3], args[6]
		if e.workdir, err = url.PathUnescape(args[4]); err != nil {
			conf.Log.Info.Printf("Warning: could not unescape workdir %q, using raw value: %v", args[4], err)
			e.workdir = args[4]
		}
		// These stand for empty fields.
		if e.shellpid == "0" {
			e.shellpid = ""
		}
		if e.workdir == "." {
			e.workdir = ""
		}
	} else if args := parseExportLine().FindStringSubmatch(line); args != nil {
		kind, datetime = exportLine, args[3]
		e.user, e.host, e.command = args[1], args[2], args[4]
	} else {
		return entry{}, otherLine
	}
	if e.t, err = time.Parse(RFC3339alt, datetime); err != nil {
		return entry{}, otherLine // It only looks like a datetime, e.g. a row of dashes
	}
	return e, kind
}

// exitCode returns an exit code of bash as the database takes it.
func exitCode(s string) sql.NullInt64 {
	n, err := strconv.ParseUint(s, 10, 8)
	return sql.NullInt64{Int64: int64(n), Valid: err == nil}
}

// An import holds the write lock of the database while it adds entries. Every
// maxWriting it lets go of the lock for a writePause, so that others can add
// theirs before their busyTimeout ends. SQLite keeps no queue for the lock;
// those who wait check at least every 100 ms whether it is free.
const (
	maxWriting = time.Second
	writePause = 150 * time.Millisecond
)

// ErrNoTimes is the error of an import where no line starts an entry.
var ErrNoTimes = errors.New("none of these commands has a time, so nothing was imported; " +
	"try it in a terminal that was opened after `bashistdb -init`")

// CheckTimes returns ErrNoTimes if nothing in the history can be imported.
// fromPrompt tells that it is for AddFromPrompt.
func CheckTimes(history []byte, fromPrompt bool) error {
	var err error
	for line := range strings.Lines(string(history)) {
		if _, kind := parseEntry(strings.TrimSuffix(line, "\n")); kind != otherLine {
			return nil
		}
		if strings.TrimSpace(line) != "" {
			err = ErrNoTimes
		}
		if fromPrompt {
			break // The other lines belong to a command that has no time.
		}
	}
	return err
}

// AddFromBuffer reads from a buffered Reader and scans for lines that match
// history command's structure:
//
//	LINENUM RFC3339_DATETIME COMMAND
//
// or one of the export formats, current or older. See parseEntry for them.
//
// Bash prints a command that spans several lines with the line number and
// the timestamp on its first line only; the lines that follow belong to that
// command. Export entries do not continue that way: a line of an export that
// matches no format may be a damaged entry as well as the rest of a command.
// A line of a command that looks like an entry can not be told from one here;
// see AddFromPrompt.
//
// Upon successful encounter it tries to store it to the database. It counts
// the entries read and those failed to insert into the database —usually
// because they already exist. It reports the results in a sentence (stats
// string) because we don't anything fancier currently.
//
// If it fails, a part of a long import may be in the database already. It does
// no harm to import the same entries again.
func (d Database) AddFromBuffer(r *bufio.Reader, user, host, shellpid, workdir, exitcode string) (stats string, e error) {
	return d.add(r, false, user, host, shellpid, workdir, exitcode)
}

// AddFromPrompt is AddFromBuffer for what the prompt sends: usually one command,
// and always the output of the history command as it is. That numbers its entries
// one by one, so any other line belongs to a command, even if it looks like an
// entry. Input that people put together from files has no such order.
func (d Database) AddFromPrompt(r *bufio.Reader, user, host, shellpid, workdir, exitcode string) (stats string, e error) {
	return d.add(r, true, user, host, shellpid, workdir, exitcode)
}

func (d Database) add(r *bufio.Reader, fromPrompt bool, user, host, shellpid, workdir, exitcode string) (stats string, e error) {
	conn, err := d.Conn(context.Background())
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	resetCache, err := useImportCache(conn)
	if err != nil {
		return "", err
	}
	defer resetCache()

	tx, err := conn.BeginTx(context.Background(), nil)
	if err != nil {
		return "", fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt := tx.Stmt(d.insert)
	var writing time.Time // When this transaction got the write lock
	total, failed := 0, 0
	var noTimes error // Until the first entry
	entries := false
	var once sync.Once

	letOthersWrite := func() error {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit transaction: %w", err)
		}
		time.Sleep(writePause)
		next, err := conn.BeginTx(context.Background(), nil)
		if err != nil {
			return fmt.Errorf("begin transaction: %w", err)
		}
		tx, stmt, writing = next, next.Stmt(d.insert), time.Time{}
		return nil
	}

	store := func(e entry) error {
		if !writing.IsZero() && time.Since(writing) > maxWriting {
			if err := letOthersWrite(); err != nil {
				return err
			}
		}
		_, offset := e.t.Zone()
		_, err := stmt.Exec(e.user, e.host, e.command, e.t.UTC(), e.shellpid, e.workdir, offset, exitCode(e.exitcode))
		if writing.IsZero() {
			writing = time.Now()
		}
		// A duplicate is in the database already. We expect for ease of use,
		// the user to resubmit the whole history from time to time.
		if driverErr, ok := err.(sqlite3.Error); ok && driverErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey {
			conf.Log.Debug.Println("Duplicate entry. Ignoring.", e.user, e.host, e.command, e.t)
			failed++
			return nil
		}
		return err
	}

	// A history line opens an entry whose command may go on in the next lines;
	// it is stored once the next entry starts or the input ends.
	var open entry
	var more strings.Builder // The lines of its command after the first one
	collecting := false
	blanks := 0
	flush := func() error {
		if !collecting {
			return nil
		}
		collecting = false
		open.command += more.String()
		more.Reset()
		return store(open)
	}

	for eof := false; !eof; {
		line, err := r.ReadString('\n')
		if err == io.EOF {
			if line == "" {
				break
			}
			eof = true
		} else if err != nil {
			return "", errors.New("Error while reading stdin: " + err.Error())
		}
		line = strings.TrimSuffix(line, "\n")

		e, kind := parseEntry(line)
		if next := collecting && kind == historyLine && e.number == open.number+1; fromPrompt && total > 0 && !next {
			kind = otherLine
		}
		if kind != otherLine {
			if err := flush(); err != nil {
				return "", err
			}
			total++
			entries, noTimes = true, nil
		}
		switch {
		case kind == historyLine:
			open = e
			open.user, open.host, open.shellpid, open.workdir, open.exitcode = user, host, shellpid, workdir, exitcode
			collecting, blanks = true, 0
		case kind == exportLine:
			once.Do(func() { conf.Log.Info.Println("Bashistdb export format detected.") })
			if err := store(e); err != nil {
				return "", err
			}
		case collecting && line == "":
			// An empty line only counts if the command turns out to go on after it.
			blanks++
		case collecting:
			more.WriteString(strings.Repeat("\n", blanks+1))
			more.WriteString(line)
			blanks = 0
		default:
			conf.Log.Info.Println("Couldn't decode line, unknown format. Skipping:", line)
			total++
			failed++
			if !entries && strings.TrimSpace(line) != "" {
				noTimes = ErrNoTimes
			}
		}
	}
	if err := flush(); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", fmt.Errorf("commit transaction: %w", err)
	}
	stats = fmt.Sprintf("Processed %d entries, successful %d, failed %d.", total, total-failed, failed)
	return stats, noTimes
}

// connLog serializes connection logging and hands out strictly increasing
// timestamps. Connections are logged from concurrent handler goroutines; one
// at a time they neither contend for the database's write lock nor share a
// timestamp, which matters because datetime is connlog's primary key and the
// clock's resolution is finite.
var connLog struct {
	sync.Mutex
	last time.Time
}

// The log keeps the latest maxConnections. Each connection removes up to
// maxCleanup older ones, so that a log from before there was a limit does not
// keep the first client waiting.
const (
	maxConnections = 100000
	maxCleanup     = 1000
)

// rdnsSem bounds concurrent reverse DNS lookups triggered by LogConn.
var rdnsSem = make(chan struct{}, 8)

// LogConn logs the remote's IP address and connection time into connlog table.
// Also if it can't find a reverse lookup for the IP address inside table rlookup,
// it performs it asynchronously. Reverse lookup may fail, but we don't care.
func (d Database) LogConn(remote net.Addr) error {
	// Find IP
	ip, _, err := net.SplitHostPort(remote.String())
	if err != nil {
		return err
	}
	connLog.Lock()
	defer connLog.Unlock()
	t := time.Now()
	if !t.After(connLog.last) {
		t = connLog.last.Add(time.Nanosecond)
	}
	connLog.last = t
	// Store IP and datetime
	res, err := d.Exec(`INSERT INTO connlog VALUES (?, ?);`, t, ip)
	if err != nil {
		return err
	}
	// Row ids go up with time.
	if row, err := res.LastInsertId(); err != nil {
		return err
	} else if row > maxConnections {
		if _, err := d.Exec(`DELETE FROM connlog WHERE rowid IN
                                       (SELECT rowid FROM connlog WHERE rowid <= ? ORDER BY rowid LIMIT ?)`,
			row-maxConnections, maxCleanup); err != nil {
			return err
		}
	}
	// Perform a reverse lookup if needed without spawning unbounded goroutines.
	select {
	case rdnsSem <- struct{}{}:
		go func() {
			defer func() { <-rdnsSem }()
			var rip string
			lookupErr := d.QueryRow("SELECT ip FROM rlookup WHERE ip = ?", ip).Scan(&rip)
			if lookupErr == sql.ErrNoRows {
				if addr, lookupErr := net.LookupAddr(ip); lookupErr == nil {
					_, lookupErr = d.Exec(`INSERT INTO rlookup(ip, reverse)
                                                           VALUES(? ,?)`,
						ip, strings.Join(addr, ","))
					if lookupErr != nil {
						conf.Log.Info.Println(lookupErr)
					}
				}
			} else if lookupErr != nil {
				conf.Log.Info.Println(lookupErr)
			}
		}()
	default:
	}
	return nil
}

// migrations lead a database to the current schema, one version at a time.
var migrations = []struct{ from, to, stmt string }{
	{"1", "2", `
CREATE TABLE connlog_new (
    datetime TEXT PRIMARY KEY,
    remote   TEXT
);
INSERT INTO connlog_new SELECT datetime, remote FROM connlog;
DROP TABLE connlog;
ALTER TABLE connlog_new RENAME TO connlog;
CREATE TABLE rlookup (
    ip      TEXT PRIMARY KEY,
    reverse TEXT
);
CREATE VIEW connections AS
    SELECT datetime, remote, reverse
    FROM connlog AS c
        LEFT JOIN rlookup AS r
        ON c.remote=r.ip;`},
	{"2", "2.1", `CREATE INDEX HistoryDatetimeIdx ON history(datetime);`},
	{"2.1", "2.2", `
ALTER TABLE history ADD COLUMN shellpid TEXT DEFAULT '';
ALTER TABLE history ADD COLUMN workdir TEXT DEFAULT '';`},
	// Datetimes used to be in the time zone of the command. Records of the same
	// instant in different time zones are the same execution imported twice; the
	// first one stays, as it is the one that may have a shell pid and a workdir.
	{"2.2", "3", `
CREATE TABLE history_new (
    user      TEXT,
    host      TEXT,
    command   TEXT,
    datetime  DATETIME,
    shellpid  TEXT DEFAULT '',
    workdir   TEXT DEFAULT '',
    utcoffset INTEGER DEFAULT 0,
    PRIMARY KEY (user, host, command, datetime)
);
INSERT OR IGNORE INTO history_new(rowid, user, host, command, datetime, shellpid, workdir, utcoffset)
    SELECT rowid, user, host, command,
        coalesce(datetime(datetime) || '+00:00', datetime),
        shellpid, workdir,
        coalesce(strftime('%s', substr(datetime, 1, 19)) - strftime('%s', datetime), 0)
    FROM history ORDER BY rowid;
DROP TABLE history;
ALTER TABLE history_new RENAME TO history;
CREATE INDEX HistoryDatetimeIdx ON history(datetime);`},
	{"3", "4", `ALTER TABLE history ADD COLUMN exitcode INTEGER;`},
}

// migrate brings a database to the current schema version. It is safe to run
// on databases that already are on the latest version.
func migrate(db *sql.DB) error {
	version, err := schemaVersion(db)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if version != m.from {
			continue
		}
		if err := upgrade(db, m.from, m.to, m.stmt); err != nil {
			return fmt.Errorf("could not upgrade database to version %s: %w", m.to, err)
		}
		if version, err = schemaVersion(db); err != nil {
			return err
		}
	}
	if version != VERSION {
		return errors.New("database version different than code version and could not be migrated")
	}
	conf.Log.Debug.Println("Database on latest version.")
	return nil
}

func schemaVersion(db *sql.DB) (version string, err error) {
	err = db.QueryRow(`SELECT value FROM admin WHERE key='version'`).Scan(&version)
	return version, err
}

// upgrade performs a migration in a single transaction. Several processes may
// attempt it at once: updating the version comes first, so that one of them
// gets to do it while the rest wait and then find nothing to update.
func upgrade(db *sql.DB, from, to, stmt string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`UPDATE admin SET value=? WHERE key='version' AND value=?`, to, from)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err := tx.Exec(stmt); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	conf.Log.Info.Printf("Database upgraded to version %s.\n", to)
	return nil
}
