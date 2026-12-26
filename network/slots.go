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
	"context"
	"net"
	"slices"
	"sync"
)

// A gate lets a limited number of goroutines through at once.
type gate chan struct{}

// enter waits for its turn, unless ctx ends first.
func (g gate) enter(ctx context.Context) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g gate) leave() { <-g }

// A visitor is a connection that holds a slot. Its context ends when it loses it.
type visitor struct {
	net.Conn
	ctx    context.Context
	cancel context.CancelFunc
}

// slots bounds the connections served at once. Anyone can open a connection
// and leave it at that. So, if all slots are taken, a newcomer gets the slot of
// the visitor that has been here the longest without proving to hold the key.
type slots struct {
	size int

	mu        sync.Mutex
	taken     map[*visitor]struct{}
	strangers []*visitor // Those yet to prove that they hold the key, oldest first
}

func newSlots(size int) *slots {
	return &slots{size: size, taken: make(map[*visitor]struct{})}
}

// enter gives a slot to a connection. It returns nil if there is none to give.
func (s *slots) enter(conn net.Conn) *visitor {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.taken) >= s.size {
		if len(s.strangers) == 0 {
			return nil
		}
		s.remove(s.strangers[0])
	}
	ctx, cancel := context.WithCancel(context.Background())
	v := &visitor{conn, ctx, cancel}
	s.taken[v] = struct{}{}
	s.strangers = append(s.strangers, v)
	return v
}

// trust makes sure that a visitor keeps its slot. It returns false if the slot
// is lost already.
func (s *slots) trust(v *visitor) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.taken[v]; !ok {
		return false
	}
	s.forget(v)
	return true
}

// leave closes the connection of a visitor and frees its slot, if it still has it.
func (s *slots) leave(v *visitor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove(v)
}

func (s *slots) remove(v *visitor) {
	v.cancel()
	_ = v.Close()
	delete(s.taken, v)
	s.forget(v)
}

func (s *slots) forget(v *visitor) {
	s.strangers = slices.DeleteFunc(s.strangers, func(o *visitor) bool { return o == v })
}
