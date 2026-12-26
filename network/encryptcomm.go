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
	"encoding/gob"
	"io"
	"net"
	"runtime/debug"

	"github.com/andmarios/crypto/nacl/saltsecret"

	conf "github.com/andmarios/bashistdb/configuration"
)

// A message travels like this:
//
//	msg -> [GOB] -> [ENCRYPT] -> [GOB] -> (network) -> [de-GOB] -> [DECRYPT] -> [de-GOB] -> msg
//
// The inner gob turns the message into bytes to encrypt, the outer one tells
// the receiver where the encrypted bytes end.

// encrypt serializes and encrypts a message.
func encrypt(m Message) ([]byte, error) {
	if lowmem {
		defer debug.FreeOSMemory()
	}
	var plain bytes.Buffer
	if err := gob.NewEncoder(&plain).Encode(m); err != nil {
		return nil, err
	}
	return saltsecret.New(conf.Key, true).Encrypt(plain.Bytes())
}

// decrypt is the reverse of encrypt. It fails if the message was encrypted with
// another key.
func decrypt(encrypted []byte) (Message, error) {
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
	return m, nil
}

// dispatch sends an encrypted message.
func dispatch(conn net.Conn, encrypted []byte) error {
	return gob.NewEncoder(conn).Encode(encrypted)
}

// receive reads an encrypted message.
func receive(conn net.Conn) ([]byte, error) {
	var encrypted []byte
	err := gob.NewDecoder(io.LimitReader(conn, maxEncryptedMessageSize)).Decode(&encrypted)
	return encrypted, err
}
