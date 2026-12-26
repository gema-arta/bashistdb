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

package network

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"time"

	"github.com/andmarios/crypto/nacl/saltsecret"

	conf "github.com/andmarios/bashistdb/configuration"
)

// A message travels like this:
//
//	msg -> [GOB] -> [ENCRYPT] -> [GOB] -> (network) -> [de-GOB] -> [DECRYPT] -> [de-GOB] -> msg
//
// The inner gob turns the message into bytes to encrypt, the outer one tells
// the receiver where the encrypted bytes end. Requests are encrypted with the
// passphrase, replies with a key that comes with the request; see replykey.go.

// Whether a message comes from someone who holds the key shows only after the
// whole of it has been read and decrypted. What follows bounds the memory that
// strangers can make us use until then.
const (
	// maxEncryptedMessageSize bounds the encrypted payload read from a peer.
	maxEncryptedMessageSize = 64 << 20 // 64 MiB
	// smallMessageSize is what a message may take without waiting for its turn.
	smallMessageSize = 1 << 20 // 1 MiB
	// receiveTimeout is the time a peer has to send its message.
	receiveTimeout = 30 * time.Second
)

var (
	// keyDerivations bounds the keys derived at once. Each request has a key of
	// its own, and deriving it with scrypt takes 32 MiB.
	keyDerivations = make(gate, maxKeyDerivations)
	// largeMessages bounds the messages above smallMessageSize received at once.
	largeMessages = make(gate, 2)
)

// encrypt serializes and encrypts a message.
func encrypt(m Message) ([]byte, error) {
	if lowmem {
		defer debug.FreeOSMemory()
	}
	var plain bytes.Buffer
	if err := gob.NewEncoder(&plain).Encode(m); err != nil {
		return nil, err
	}
	if err := keyDerivations.enter(context.Background()); err != nil {
		return nil, err
	}
	defer keyDerivations.leave()
	return saltsecret.New(conf.Key, true).Encrypt(plain.Bytes())
}

// decrypt is the reverse of encrypt. It fails if the message was encrypted with
// another key, or if ctx ends before its turn comes.
func decrypt(ctx context.Context, encrypted []byte) (Message, error) {
	if err := keyDerivations.enter(ctx); err != nil {
		return Message{}, err
	}
	defer keyDerivations.leave()
	if lowmem {
		defer debug.FreeOSMemory()
	}
	plain, err := saltsecret.New(conf.Key, false).Decrypt(encrypted)
	if err != nil {
		return Message{}, err
	}
	var m Message
	if err := gob.NewDecoder(bytes.NewReader(plain)).Decode(&m); err != nil {
		return Message{}, err
	}
	m.id = int64(binary.BigEndian.Uint64(encrypted)) // It starts with the nonce.
	return m, nil
}

// dispatch sends an encrypted message.
func dispatch(conn net.Conn, encrypted []byte) error {
	return gob.NewEncoder(conn).Encode(encrypted)
}

// receive reads a message and decrypts it with the given function. It gives up when ctx ends.
func receive(ctx context.Context, conn net.Conn, decrypt func(context.Context, []byte) (Message, error)) (Message, error) {
	header, size, err := readHeader(conn)
	if err != nil {
		return Message{}, err
	}
	if size > maxEncryptedMessageSize {
		return Message{}, fmt.Errorf("message of %d bytes is too large", size)
	}

	// The buffer grows with the data that arrives. The gob package would go
	// ahead and allocate what the header announces.
	raw := bytes.NewBuffer(header)
	small := min(size, smallMessageSize)
	if _, err := io.CopyN(raw, conn, small); err != nil {
		return Message{}, err
	}
	if size > small {
		if err := largeMessages.enter(ctx); err != nil {
			return Message{}, err
		}
		defer largeMessages.leave()
		_ = conn.SetReadDeadline(time.Now().Add(receiveTimeout)) // Waiting was not the peer's fault.
		if _, err := io.CopyN(raw, conn, size-small); err != nil {
			return Message{}, err
		}
	}

	var encrypted []byte
	if err := gob.NewDecoder(raw).Decode(&encrypted); err != nil {
		return Message{}, err
	}
	return decrypt(ctx, encrypted)
}

// readHeader reads the length that a gob message starts with: a byte up to 127
// is the length itself, any other is the negated count of the bytes that hold
// it, high byte first.
func readHeader(r io.Reader) (header []byte, size int64, err error) {
	header = make([]byte, 1)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, 0, err
	}
	if header[0] <= 127 {
		return header, int64(header[0]), nil
	}
	count := -int(int8(header[0]))
	if count > 7 { // More does not fit in size; it would be too large anyway.
		return nil, 0, errors.New("not a bashistdb message")
	}
	length := make([]byte, count)
	if _, err := io.ReadFull(r, length); err != nil {
		return nil, 0, err
	}
	for _, b := range length {
		size = size<<8 | int64(b)
	}
	return append(header, length...), size, nil
}
