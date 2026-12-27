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
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"runtime/debug"

	"golang.org/x/crypto/nacl/secretbox"

	conf "github.com/andmarios/bashistdb/configuration"
)

// Deriving a key from the passphrase is slow on purpose, so that nobody can try
// many passphrases. With a key for each message, both sides would do it twice
// in an exchange. Instead, a request brings along the key for its reply. That
// key is random and serves a single request, so it needs no derivation, and the
// encryption of the request keeps it secret.
//
// Older clients send no such key and older servers ignore it. In both cases the
// reply is encrypted with the passphrase, like the request.
//
// Such a reply does not tell which request it belongs to. Somebody could have
// recorded it to send it again, and the client would believe that its commands
// arrived. So once a server has used the key of a request, the client leaves a
// mark and takes nothing less from that server.

const (
	replyKeySize = 32
	nonceSize    = 24
)

func newReplyKey() []byte {
	key := make([]byte, replyKeySize)
	_, _ = rand.Read(key) // It never returns an error.
	return key
}

// encryptReply encrypts a reply with the key that came with the request.
func encryptReply(m Message, key []byte) ([]byte, error) {
	if len(key) != replyKeySize {
		return encrypt(m)
	}
	return seal(m, key)
}

// markSealed remembers that the server uses the keys of requests.
func markSealed() {
	f, err := os.OpenFile(conf.Sealed, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		conf.Log.Info.Println("Could not remember that the server protects its replies:", err)
		return
	}
	_ = f.Close()
}

// markedSealed tells whether the server used the key of a request before.
func markedSealed() bool {
	_, err := os.Stat(conf.Sealed)
	return !errors.Is(err, os.ErrNotExist)
}

// decryptReply is the reverse of encryptReply.
func decryptReply(ctx context.Context, encrypted, key []byte) (Message, error) {
	if m, ok, err := unseal(encrypted, key); ok {
		m.sealed = true
		return m, err
	}
	if markedSealed() {
		return Message{}, fmt.Errorf("refused a reply that was not made for this request; somebody may have recorded it "+
			"before the server was upgraded. If the server is back at an older version, delete %s", conf.Sealed)
	}
	return decrypt(ctx, encrypted)
}

// seal serializes, compresses and encrypts a message with a key that is used as it is.
func seal(m Message, key []byte) ([]byte, error) {
	if lowmem {
		defer debug.FreeOSMemory()
	}
	var plain bytes.Buffer
	z := zlib.NewWriter(&plain)
	if err := gob.NewEncoder(z).Encode(m); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	// The same request may arrive twice, so the nonce has to be random even
	// though the key is meant for one reply.
	var nonce [nonceSize]byte
	_, _ = rand.Read(nonce[:])
	return secretbox.Seal(nonce[:], plain.Bytes(), &nonce, (*[replyKeySize]byte)(key)), nil
}

// unseal is the reverse of seal. ok tells whether the message was sealed with this key.
func unseal(sealed, key []byte) (m Message, ok bool, err error) {
	if lowmem {
		defer debug.FreeOSMemory()
	}
	if len(sealed) < nonceSize {
		return Message{}, false, nil
	}
	plain, ok := secretbox.Open(nil, sealed[nonceSize:], (*[nonceSize]byte)(sealed), (*[replyKeySize]byte)(key))
	if !ok {
		return Message{}, false, nil
	}
	z, err := zlib.NewReader(bytes.NewReader(plain))
	if err != nil {
		return Message{}, true, err
	}
	err = gob.NewDecoder(z).Decode(&m)
	return m, true, err
}
