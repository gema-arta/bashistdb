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
	"runtime/debug"

	"golang.org/x/crypto/nacl/secretbox"
)

// Deriving a key from the passphrase is slow on purpose, so that nobody can try
// many passphrases. With a key for each message, both sides would do it twice
// in an exchange. Instead, a request brings along the key for its reply. That
// key is random and serves a single request, so it needs no derivation, and the
// encryption of the request keeps it secret.
//
// Older clients send no such key and older servers ignore it. In both cases the
// reply is encrypted with the passphrase, like the request.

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

// decryptReply is the reverse of encryptReply.
func decryptReply(ctx context.Context, encrypted, key []byte) (Message, error) {
	if m, ok, err := unseal(encrypted, key); ok {
		m.sealed = true
		return m, err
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
