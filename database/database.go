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
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/mattn/go-sqlite3"
)

// Golang's RFC3339 does not comply with all RFC3339 representations
const RFC3339alt = "2006-01-02T15:04:05-0700"

// VERSION is the database's schema supported version.
// If your database is older it will be automatically migrated.
// If it is newer you have to update your bashistdb copy.
const VERSION = "2.2"

// A Database holds a bashistdb database.
type Database struct {
	*sql.DB
	statements
}

type statements struct {
	insert *sql.Stmt
}

// NewWithPath creates a new Database using the given path instead of conf.Database.
// This is primarily useful for tests that need an in-memory database.
func NewWithPath(path string) (Database, error) {
	originalDB := conf.Database
	conf.Database = path
	defer func() { conf.Database = originalDB }()
	return New()
}

// busyTimeout is how long to wait for other processes to release the database.
const busyTimeout = 5 * time.Second

func sqliteDSN(path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%s_busy_timeout=%d", path, sep, busyTimeout.Milliseconds())
}

// useWAL switches the database to write-ahead logging, which the file then
// remembers. SQLite ignores the busy timeout for the switch and fails at once
// if another process has the database open, so the waiting happens here.
func useWAL(db *sql.DB) error {
	deadline := time.Now().Add(busyTimeout)
	for {
		_, err := db.Exec(`PRAGMA journal_mode=WAL`)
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
	if path == ":memory:" || strings.HasPrefix(path, "file:") {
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

// New returns a new Database instance. It gets the filename for the
// database from the configuration package. A database without a schema gets
// one. An existing one is migrated if it has an older schema version than
// current.
func New() (Database, error) {
	if err := createPrivate(conf.Database); err != nil {
		return Database{}, err
	}
	// SQLite3 provides concurrency in the library level, thus we don't
	// need to implement locking. WAL mode and busy_timeout help concurrent
	// shells and server handlers avoid SQLITE_BUSY errors.
	db, err := sql.Open("sqlite3", sqliteDSN(conf.Database))
	if err != nil {
		return Database{}, err
	}
	if err := useWAL(db); err != nil {
		_ = db.Close()
		return Database{}, err
	}
	// Whether the file exists says little: it may be empty, or another
	// process may be creating it right now. The schema does.
	var objects int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master`).Scan(&objects); err != nil {
		_ = db.Close()
		return Database{}, err
	}
	if objects == 0 {
		conf.Log.Info.Println("New database. Creating tables.")
		err = initDB(db)
	} else {
		conf.Log.Info.Println("Database file found.")
		err = migrate(db)
	}
	if err != nil {
		_ = db.Close()
		return Database{}, err
	}
	// Prepare various statements that may be used frequently.
	insert, err := db.Prepare("INSERT INTO history(user, host, command, datetime, shellpid, workdir) VALUES(?, ?, ?, ?, ?, ?)")
	if err != nil {
		_ = db.Close()
		return Database{}, err
	}
	return Database{db, statements{insert}}, nil
}

// initDB creates the schema of a new database. Several processes may do it
// at once for the same file, so every statement is safe to repeat and all of
// them take effect together.
func initDB(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt := `
CREATE TABLE IF NOT EXISTS history (
    user     TEXT,
    host     TEXT,
    command  TEXT,
    datetime DATETIME,
    shellpid TEXT DEFAULT '',
    workdir  TEXT DEFAULT '',
    PRIMARY KEY (user, command, datetime)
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

// AddRecord tries to insert a new record in the database,
// if the record already exists, it updates the count
// Note: function isn't used anywhere, may need testing if used.
func (d Database) AddRecord(user, host, command string, time time.Time, shellpid, workdir string) error {
	// Try to insert row
	_, err := d.insert.Exec(user, host, command, time, shellpid, workdir)
	if err != nil {
		// If failed due to duplicate primary key, then ignore error
		// We expect for ease of use, the user to resubmit the whole
		// history from time to time.
		if driverErr, ok := err.(sqlite3.Error); ok {
			if driverErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey {
				conf.Log.Debug.Println("Duplicate entry. Ignoring.", user, host, command, time)
			} else {
				return err
			}
		} else { // Normally we can never reach this. Should we omit it?
			return err
		}
	}
	return nil
}

// A parseline parses history output lines of the following format:
//
//	LINENUM RFC3339_DATETIME COMMAND
var parseLine = regexp.MustCompile(`^ *[0-9]+\*? *([0-9T:+-]{24,24}) *(.*)`)

// A parseExportLine parses export formatted output from bashistdb:
//
//	USER HOSTNAME RFC3339_DATETIME COMMAND
//
// ([a-zA-Z_][a-zA-Z0-9_-]*) ([a-zA-Z0-9][a-zA-Z0-9.-]*) *([0-9T:+-]{24,24}) *(.*)
var parseExportLine = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_-]*) ([a-zA-Z0-9][a-zA-Z0-9.-]*) *([0-9T:+-]{24,24}) *(.*)`)

// A parseExportLineExt parses extended export format with PID and URL-encoded CWD:
//
//	USER HOSTNAME PID URL_ENCODED_CWD RFC3339_DATETIME COMMAND
var parseExportLineExt = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_-]*) ([a-zA-Z0-9][a-zA-Z0-9.-]*) +(\d+) +(\S+) +([0-9T:+-]{24,24}) +(.*)`)

// AddFromBuffer reads from a buffered Reader and scans for lines that match
// history command's structure:
//
//	LINENUM RFC3339_DATETIME COMMAND
//
// or extended export format:
//
//	USER HOSTNAME PID URL_ENCODED_CWD RFC3339_DATETIME COMMAND
//
// or old export format:
//
//	USER HOSTNAME RFC3339_DATETIME COMMAND
//
// Bash prints a command that spans several lines with the line number and
// the timestamp on its first line only; the lines that follow belong to that
// command. Export entries do not continue that way: a line of an export that
// matches no format may be a damaged entry as well as the rest of a command.
//
// Upon successful encounter it tries to store it to the database. It counts
// the entries read and those failed to insert into the database —usually
// because they already exist. It reports the results in a sentence (stats
// string) because we don't anything fancier currently.
func (d Database) AddFromBuffer(r *bufio.Reader, user, host, shellpid, workdir string) (stats string, e error) {
	tx, err := d.Begin()
	if err != nil {
		return "", fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt := tx.Stmt(d.insert)
	total, failed := 0, 0
	var once sync.Once

	// The entry at hand. A history line opens an entry whose command may go
	// on in the next lines; it is stored once the next entry starts or the
	// input ends.
	var lineUser, lineHost, lineCommand, linePid, lineCwd string
	var lineTime time.Time
	collecting := false
	blanks := 0

	store := func() error {
		_, err := stmt.Exec(lineUser, lineHost, lineCommand, lineTime, linePid, lineCwd)
		// A duplicate is in the database already. We expect for ease of use,
		// the user to resubmit the whole history from time to time.
		if driverErr, ok := err.(sqlite3.Error); ok && driverErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey {
			conf.Log.Debug.Println("Duplicate entry. Ignoring.", lineUser, lineHost, lineCommand, lineTime)
			failed++
			return nil
		}
		return err
	}
	flush := func() error {
		if !collecting {
			return nil
		}
		collecting = false
		return store()
	}
	abort := func(err error) (string, error) {
		_ = tx.Rollback()
		return "", err
	}

	eof := false
	for !eof {
		historyLine, err := r.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				if historyLine == "" {
					break
				}
				eof = true
			} else {
				return "", errors.New("Error while reading stdin: " + err.Error())
			}
		}

		// Try default history format first (most common):
		//     LINENUM RFC3339_DATETIME COMMAND
		args := parseLine.FindStringSubmatch(historyLine)
		if len(args) == 3 {
			t, err := time.Parse(RFC3339alt, args[1])
			if err != nil {
				return abort(err)
			}
			if err := flush(); err != nil {
				return abort(err)
			}
			total++
			lineUser, lineHost, lineCommand = user, host, strings.TrimSuffix(args[2], "\n")
			linePid, lineCwd, lineTime = shellpid, workdir, t
			collecting, blanks = true, 0
			continue
		} else {
			// Try extended export format (new, 6 fields):
			//     USER HOSTNAME PID URL_ENCODED_CWD RFC3339_DATETIME COMMAND
			args = parseExportLineExt.FindStringSubmatch(historyLine)
			if len(args) == 7 {
				t, err := time.Parse(RFC3339alt, args[5])
				if err != nil {
					return abort(err)
				}
				cwd, err := url.PathUnescape(args[4])
				if err != nil {
					conf.Log.Info.Printf("Warning: could not unescape workdir %q, using raw value: %v", args[4], err)
					cwd = args[4]
				}
				if err := flush(); err != nil {
					return abort(err)
				}
				total++
				once.Do(func() { conf.Log.Info.Println("Bashistdb extended export format detected.") })
				lineUser, lineHost, lineCommand, linePid, lineCwd, lineTime = args[1], args[2], strings.TrimSuffix(args[6], "\n"), args[3], cwd, t
			} else {
				// Try old export format (4 fields):
				//     USER HOSTNAME RFC3339_DATETIME COMMAND
				args = parseExportLine.FindStringSubmatch(historyLine)
				if len(args) == 5 {
					t, err := time.Parse(RFC3339alt, args[3])
					if err != nil {
						return abort(err)
					}
					if err := flush(); err != nil {
						return abort(err)
					}
					total++
					once.Do(func() { conf.Log.Info.Println("Bashistdb export format detected.") })
					lineUser, lineHost, lineCommand, linePid, lineCwd, lineTime = args[1], args[2], strings.TrimSuffix(args[4], "\n"), "", "", t
				} else if collecting {
					// A line of the command being collected. An empty line only
					// counts if the command turns out to go on after it.
					if historyLine == "\n" {
						blanks++
					} else {
						lineCommand += strings.Repeat("\n", blanks+1) + strings.TrimSuffix(historyLine, "\n")
						blanks = 0
					}
					continue
				} else {
					conf.Log.Info.Println("Couldn't decode line, unknown format. Skipping:", historyLine)
					total++
					failed++
					continue
				}
			}
		}

		if err := store(); err != nil {
			return abort(err)
		}
	}
	if err := flush(); err != nil {
		return abort(err)
	}
	if err = tx.Commit(); err != nil {
		return "", fmt.Errorf("commit transaction: %w", err)
	}
	stats = fmt.Sprintf("Processed %d entries, successful %d, failed %d.", total, total-failed, failed)
	return stats, nil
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
	_, err = d.Exec(`INSERT INTO connlog VALUES (?, ?);`, t, ip)
	if err != nil {
		return err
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

// migrate is a unexported function that handles database migrations.
// It is safe to run on databases that already are on latest version.
func migrate(d *sql.DB) error {
	var version string
	err := d.QueryRow(`SELECT value FROM admin WHERE key LIKE "version"`).Scan(&version)
	if err != nil {
		return err
	}

	switch version {
	case "1":
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		stmt := `CREATE TABLE connlog_new(
                             datetime TEXT PRIMARY KEY,
                             remote   TEXT);
                         INSERT INTO connlog_new
                            SELECT datetime, remote FROM connlog;
                         DROP TABLE connlog;
                         ALTER TABLE connlog_new RENAME TO 'connlog';
                         CREATE TABLE rlookup (
                             ip      TEXT PRIMARY KEY,
                             reverse TEXT
                         );
                         CREATE VIEW connections AS
                             SELECT datetime, remote, reverse
                                FROM connlog AS c
                                LEFT JOIN rlookup AS r
                                ON c.remote = r.ip;`
		if _, err = tx.Exec(stmt); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE admin SET value=? WHERE key LIKE 'version'`, "2"); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		conf.Log.Info.Println("Database upgraded to version 2.")
		fallthrough
	case "2":
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`CREATE INDEX HistoryDatetimeIdx ON history(datetime)`); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE admin SET value=? WHERE key LIKE 'version'`, "2.1"); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		conf.Log.Info.Println("Database upgraded to version 2.1.")
		fallthrough
	case "2.1":
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`ALTER TABLE history ADD COLUMN shellpid TEXT DEFAULT ''`); err != nil {
			return err
		}
		if _, err = tx.Exec(`ALTER TABLE history ADD COLUMN workdir TEXT DEFAULT ''`); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE admin SET value=? WHERE key LIKE 'version'`, "2.2"); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		conf.Log.Info.Println("Database upgraded to version 2.2.")
		fallthrough
	case "2.2":
		conf.Log.Debug.Println("Database on latest version.")
	}

	// Re-read version after migration since the local variable is stale.
	err = d.QueryRow(`SELECT value FROM admin WHERE key LIKE "version"`).Scan(&version)
	if err != nil {
		return err
	}
	if version != VERSION {
		return errors.New("database version different than code version and could not be migrated")
	}

	return nil
}
