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

// Package network provides network functions for bashistdb.
package network

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
	"github.com/andmarios/bashistdb/result"
	"github.com/andmarios/bashistdb/version"
)

// Message Types
const (
	RESULT  = "result"  // (query) results that should be printed
	HISTORY = "history" // history to import
	QUERY   = "query"   // query to run
	LOGINFO = "info"    // results that should go to log.Info
)

// A Message is the communication unit between server and client.
type Message struct {
	Type     string
	Payload  []byte
	User     string
	Hostname string
	QParams  conf.QueryParams
	Version  string
	ShellPID string
	Workdir  string
	ExitCode string // Empty if it is not known.
	// ReplyKey is the key that a request brings along for its reply.
	ReplyKey []byte
	// Error marks a payload that is an error message rather than a result.
	// It rides on the usual message type so that older clients, which do not
	// know the flag, keep handling the payload as they always did.
	Error bool
	// Reads is the version of the export format that the server can import; see
	// result.EXPORT_VERSION. It comes with the replies.
	Reads int
	// KnowsNames tells that the server understands QueryParams.LiteralUser and
	// LiteralHost. It comes with the replies.
	KnowsNames bool

	// These do not travel with the message.
	id         int64 // Tells requests apart; see replay.go.
	sealed     bool  // Whether a reply was encrypted with the ReplyKey. Older servers do not do that.
	fromPrompt bool  // Whether the payload is for database.AddFromPrompt.
}

var db database.Database

// ServerMode is the server process of bashistdb.
func ServerMode() error {
	if lowmem {
		conf.Log.Debug.Println("Lowmem build.")
	}
	var err error
	db, err = database.New()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	s, err := net.Listen("tcp", conf.Address)
	if err != nil {
		return err
	}
	conf.Log.Info.Println("bashistdb", version.Version, "listening on:", conf.Address)
	return serve(s)
}

// maxConcurrentConns bounds simultaneously handled client connections.
const maxConcurrentConns = 64

// serve accepts connections until the listener closes.
func serve(l net.Listener) error {
	s := newSlots(maxConcurrentConns)
	for {
		conn, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			// A burst of failures, e.g. out of file descriptors, would
			// otherwise spin and flood the log.
			conf.Log.Info.Println("ERROR:", err.Error())
			time.Sleep(100 * time.Millisecond)
			continue
		}
		v := s.enter(conn)
		if v == nil {
			conf.Log.Info.Printf("Rejecting connection from %s: too many concurrent connections.\n", conn.RemoteAddr())
			_ = conn.Close()
			continue
		}
		conf.Log.Info.Printf("Connection from %s.\n", conn.RemoteAddr())
		go func() {
			defer s.leave(v)
			handleConn(v, func() bool { return s.trust(v) })
		}()
	}
}

// ClientMode is the client process fo bashistdb.
func ClientMode() error {
	if lowmem {
		conf.Log.Debug.Println("Lowmem build.")
	}

	switch conf.Operation {
	case conf.OP_IMPORT: // If Operation == OP_IMPORT, attempt to read from Stdin
		history, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		// Only the prompt sets it. For the first command, it is empty.
		shellpid, fromPrompt := os.LookupEnv("BASHISTDB_PID")
		rest, commands, err := database.Split(history, fromPrompt)
		if err != nil {
			return err
		}
		msg := Message{Type: HISTORY, Payload: rest, User: conf.User,
			Hostname: conf.Hostname, ShellPID: shellpid, fromPrompt: fromPrompt,
			Workdir: os.Getenv("BASHISTDB_CWD"), ExitCode: os.Getenv("BASHISTDB_EXIT")}
		// The outbox sends commands in a format that no server misreads.
		for _, command := range commands {
			m := msg
			m.Payload, m.fromPrompt = command, true
			if err := keep(m); err != nil {
				conf.Log.Info.Println("Could not use the outbox, so an older server may cut some commands:", err)
				msg.Payload = history
				break
			}
		}
		reply, err := exchange(msg)
		if err != nil {
			if keepErr := keep(msg); keepErr != nil {
				return fmt.Errorf("%w; could not keep the commands for later either: %w", err, keepErr)
			}
			return fmt.Errorf("%w; the commands are kept in %s until the next import", err, conf.Outbox)
		}
		conf.Log.Info.Println("Received:", string(reply.Payload))
		if err := sendKept(reply); err != nil {
			return fmt.Errorf("could not send the commands kept from before: %w", err)
		}
	case conf.OP_QUERY:
		reply, err := exchange(Message{Type: QUERY, User: conf.User, Hostname: conf.Hostname, QParams: conf.QParams})
		tellAboutKept(err == nil && !readsExports(reply))
		if err != nil {
			return err
		}
		if !reply.KnowsNames {
			tellAboutNames(conf.QParams)
		}
		out := bufio.NewWriter(os.Stdout)
		_, _ = out.Write(reply.Payload)
		_ = out.WriteByte('\n')
		if err := out.Flush(); err != nil {
			return fmt.Errorf("could not write the result: %w", err)
		}
		conf.HintIfEmpty(len(reply.Payload))
	default:
		return errors.New("unknown function")
	}
	return nil
}

// tellAboutNames warns the user if an older server takes a name in the query for
// a pattern.
func tellAboutNames(qp conf.QueryParams) {
	if qp.Type == conf.QUERY_ROW || qp.Type == conf.DELETE { // These go by the row id.
		return
	}
	tell := func(name string, literal bool) {
		if literal && strings.ContainsAny(name, "_%") {
			conf.Log.Printf("The server is too old to look for the name %s only: _ and %% stand for any characters there. "+
				"The result may have commands of others.", name)
		}
	}
	tell(qp.User, qp.LiteralUser)
	tell(qp.Host, qp.LiteralHost)
}

// dialTimeout is how long to wait for a server that does not answer. The system
// would wait for minutes, while each prompt starts another client.
const dialTimeout = 10 * time.Second

// exchange sends a message to the server and returns the reply. If the server
// replies with an error, that is the error returned.
func exchange(msg Message) (Message, error) {
	msg.Version = version.Version
	msg.ReplyKey = newReplyKey()
	// This takes a while. Do it before the server starts waiting for us.
	encrypted, err := encrypt(msg)
	if err != nil {
		return Message{}, err
	}

	conf.Log.Debug.Println("Connecting to: ", conf.Address)
	conn, err := net.DialTimeout("tcp", conf.Address, dialTimeout)
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if err := dispatch(conn, encrypted); err != nil {
		return Message{}, err
	}
	conf.Log.Info.Println("Sent request.")

	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	reply, err := receive(context.Background(), conn, func(ctx context.Context, encrypted []byte) (Message, error) {
		return decryptReply(ctx, encrypted, msg.ReplyKey)
	})
	if err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return Message{}, errors.New("server did not respond within 60 seconds")
		}
		if err == io.EOF { // This is how it treats strangers.
			return Message{}, errors.New("the server hung up without a reply; check that it has the same passphrase")
		}
		return Message{}, err
	}

	if reply.Type != RESULT && reply.Type != LOGINFO {
		// Older servers encrypt replies with the passphrase, as we do with
		// requests, so somebody in between could send us back our own.
		return Message{}, errors.New("what the server sent is not a reply")
	}
	if reply.sealed {
		markSealed()
	}
	if reply.Version != version.Version {
		conf.Log.Info.Println("Server runs different bashistdb version from client:", reply.Version)
	}
	if reply.Error {
		return Message{}, errors.New(string(reply.Payload))
	}
	return reply, nil
}

// store adds the history of a message to a database. What the message does not
// tell a server matters for older clients only; see database.Split.
func store(db database.Database, msg Message) (stats string, err error) {
	add := db.AddFromBuffer
	if msg.fromPrompt || msg.ShellPID != "" { // Only the prompt knows the shell.
		add = db.AddFromPrompt
	}
	r := bufio.NewReader(bytes.NewReader(msg.Payload))
	return add(r, msg.User, msg.Hostname, msg.ShellPID, msg.Workdir, msg.ExitCode)
}

// handleConn is the server code that handles clients (reads message type and performs relevant operation).
// It calls trust once the client has proven to hold the key, and stops if that returns false.
func handleConn(conn *visitor, trust func() bool) {
	// Deadline for reading the client message.
	_ = conn.SetDeadline(time.Now().Add(receiveTimeout))

	msg, err := receive(conn.ctx, conn, decrypt)
	if err != nil {
		conf.Log.Info.Println(err, "["+conn.RemoteAddr().String()+"]")
		return
	}
	first, firstErr := firstTime(msg)
	if firstErr == nil && !first {
		conf.Log.Info.Printf("Refused a request that was here before. Somebody may have recorded it. [%s]\n", conn.RemoteAddr())
		return
	}
	if !trust() {
		return
	}

	// Clear deadline during processing (imports may take a while).
	_ = conn.SetDeadline(time.Time{})

	// Logged only once the client has proven to hold the key: logging costs
	// a database write and a reverse lookup, which strangers should not be
	// able to trigger. The write may have to wait for others that write; the
	// reply does not wait for it, only the slot of the connection does.
	logged := make(chan struct{})
	go func(db database.Database) {
		defer close(logged)
		if err := db.LogConn(conn.RemoteAddr()); err != nil {
			conf.Log.Info.Println("ERROR:", err.Error())
		}
	}(db)
	defer func() { <-logged }()

	if msg.Version != version.Version {
		conf.Log.Info.Println("Client runs different bashistdb version from server:", msg.Version)
	}

	// An error is reported as such, so that clients fail instead of printing it as a result.
	var output []byte
	failed := false
	switch {
	case firstErr != nil:
		conf.Log.Info.Println("ERROR:", firstErr.Error())
		output, failed = []byte(firstErr.Error()), true
	case msg.Type == HISTORY:
		res, err := store(db, msg)
		// Older clients would keep commands without times and send them forever.
		if err != nil && !errors.Is(err, database.ErrNoTimes) {
			conf.Log.Info.Println("ERROR:", err.Error())
			output, failed = []byte(err.Error()), true
		} else {
			conf.Log.Info.Println("Client sent history: ", res)
			output = []byte(res)
		}
	case msg.Type == QUERY:
		output, err = db.RunQuery(msg.QParams)
		if err != nil {
			conf.Log.Info.Println("ERROR:", err.Error())
			output, failed = []byte(err.Error()), true
		}
		conf.Log.Info.Printf("Client sent %s query for '%s' as '%s'@'%s', '%s' format.\n",
			msg.Type, msg.QParams.Command, msg.QParams.User, msg.QParams.Host, msg.QParams.Format)
	}

	reply := Message{Type: RESULT, Payload: output, Version: version.Version, Reads: result.EXPORT_VERSION, KnowsNames: true}
	if msg.Type == HISTORY {
		reply.Type = LOGINFO
	}
	reply.Error = failed
	encrypted, err := encryptReply(reply, msg.ReplyKey)
	if err != nil {
		conf.Log.Println(err)
		return
	}
	// Deadline for writing the reply.
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if err := dispatch(conn, encrypted); err != nil {
		conf.Log.Println(err)
	}
}
