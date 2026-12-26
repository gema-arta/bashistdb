package network

import (
	"bytes"
	"context"
	"math/rand"
	"net"
	"strings"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
)

// pipe returns one end of a connection. The other one closes with the test.
func pipe(t *testing.T) net.Conn {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { _, _ = a.Close(), b.Close() })
	return a
}

func TestNewcomerTakesSlotOfOldestStranger(t *testing.T) {
	s := newSlots(3)
	friend, first, second := s.enter(pipe(t)), s.enter(pipe(t)), s.enter(pipe(t))
	if !s.trust(friend) {
		t.Fatal("a visitor with a slot should be able to keep it")
	}

	newcomer := s.enter(pipe(t))
	if newcomer == nil {
		t.Fatal("a newcomer should get the slot of a stranger")
	}
	if first.ctx.Err() == nil || s.trust(first) {
		t.Error("the oldest stranger should have lost its slot")
	}
	if friend.ctx.Err() != nil || second.ctx.Err() != nil {
		t.Error("everyone else should have kept theirs")
	}

	s.leave(first) // Its handler ends some time later, which should not free the slot again.
	if !s.trust(second) || !s.trust(newcomer) {
		t.Fatal("visitors with a slot should be able to keep it")
	}
	if s.enter(pipe(t)) != nil {
		t.Error("there should be no slot left when all visitors hold the key")
	}
	s.leave(friend)
	if s.enter(pipe(t)) == nil {
		t.Error("a visitor that leaves should free its slot")
	}
}

func TestDecryptStopsWaitingWithItsContext(t *testing.T) {
	for i := 0; i < maxKeyDerivations; i++ {
		_ = keyDerivations.enter(context.Background())
		defer keyDerivations.leave()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if _, err := decrypt(ctx, make([]byte, 100)); err != context.DeadlineExceeded {
		t.Errorf("no more than %d keys should be derived at once, got: %v", maxKeyDerivations, err)
	}
}

func TestReceive(t *testing.T) {
	conf.Key = []byte("test-key")
	large := make([]byte, 3*smallMessageSize) // Random, so that it does not compress.
	rand.New(rand.NewSource(1)).Read(large)

	for name, payload := range map[string][]byte{"empty": nil, "small": []byte("ls"), "large": large} {
		encrypted, err := encrypt(Message{Type: HISTORY, Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		a, b := net.Pipe()
		go func() { _ = dispatch(a, encrypted) }()
		msg, err := receive(context.Background(), b, decrypt)
		if err != nil || msg.Type != HISTORY || !bytes.Equal(msg.Payload, payload) {
			t.Errorf("%s message should arrive as it was sent, got type %q, %d bytes, error %v", name, msg.Type, len(msg.Payload), err)
		}
		_, _ = a.Close(), b.Close()
	}
}

func TestReceiveRefusesOversizedMessages(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _, _ = a.Close(), b.Close() }()
	go func() { _, _ = a.Write([]byte{0xfc, 0x04, 0x00, 0x00, 0x01}) }() // 64 MiB and a byte

	if _, err := receive(context.Background(), b, decrypt); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("a message above the limit should be refused by its header, got: %v", err)
	}
}
