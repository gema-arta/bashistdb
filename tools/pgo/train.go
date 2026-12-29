//go:build ignore

/*
Command train works with a made-up history the way people do, while clang counts
which parts of SQLite are used most. With these counts make pgo builds a faster
bashistdb. It only links with clang's -fprofile-generate, see the Makefile.
*/
package main

// int __llvm_profile_write_file(void);
import "C"

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
)

const entries = 20000

func main() {
	if err := train(); err != nil {
		log.Fatalln(err)
	}
	// A Go program ends without the exit handlers of C, which would do this.
	if C.__llvm_profile_write_file() != 0 {
		log.Fatalln("could not write the profile")
	}
}

func train() error {
	dir, err := os.MkdirTemp("", "bashistdb-train")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "history")
	log.Println("The trial history stays in", dir)

	var old bytes.Buffer
	for i := range entries {
		writeEntry(&old, i)
	}
	for range 2 { // The second time all of them are in the database already
		if err := use(path, func(db database.Database) error {
			_, err := db.AddFromBuffer(bufio.NewReader(bytes.NewReader(old.Bytes())), "user", "host", "1", "/home/user", "0")
			return err
		}); err != nil {
			return err
		}
	}

	// Each command from the prompt and each search is a run of its own.
	for i := range 50 {
		var one bytes.Buffer
		writeEntry(&one, entries+i)
		if err := use(path, func(db database.Database) error {
			_, err := db.AddFromPrompt(bufio.NewReader(&one), "user", "host", "1", "/home/user", "0")
			return err
		}); err != nil {
			return err
		}
	}
	for range 5 {
		for _, q := range []conf.QueryParams{
			{Type: conf.QUERY, Command: "%file12%"},
			{Type: conf.QUERY, Command: "%make%", Unique: true},
			{Type: conf.QUERY, Command: "file[0-9]*7 ", Regex: true},
			{Type: conf.QUERY, Command: "%", Format: conf.FORMAT_EXPORT},
			{Type: conf.QUERY_LASTK, Command: "%", Kappa: 20},
			{Type: conf.QUERY_TOPK, Command: "%", Kappa: 20},
			{Type: conf.QUERY_CONTENT, Command: "%file77%", AfterContent: 2, BeforeContent: 2},
			{Type: conf.QUERY_FUZZY, Command: "mkfl"},
			{Type: conf.QUERY_USERS},
		} {
			q.User, q.Host = "%", "%"
			if q.Format == "" {
				q.Format = conf.FORMAT_COMMAND_LINE
			}
			if err := use(path, func(db database.Database) error { return db.WriteQuery(bufio.NewWriter(io.Discard), q) }); err != nil {
				return fmt.Errorf("%s: %w", q.Type, err)
			}
		}
	}
	return nil
}

// use opens the database for one task, like a run of bashistdb does.
func use(path string, task func(database.Database) error) error {
	db, err := database.NewWithPath(path)
	if err != nil {
		return err
	}
	if err := task(db); err != nil {
		_ = db.Close()
		return err
	}
	return db.Close()
}

// writeEntry writes a line like those of the history command.
func writeEntry(w io.Writer, i int) {
	commands := []string{"cd ~/src/project%d", "make file%d ", "git commit -m 'Change file%d in many ways'", "ls -l", "vim src/file%d.go"}
	command := strings.ReplaceAll(commands[i%len(commands)], "%d", strconv.Itoa(i%3000))
	t := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute)
	_, _ = fmt.Fprintf(w, "%5d  %s %s\n", i+1, t.Format("2006-01-02T15:04:05-0700"), command)
}
