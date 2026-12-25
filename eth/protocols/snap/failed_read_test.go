// Copyright 2026 The go-vinu Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.

package snap

import (
	"bytes"
	"errors"
	"math/big"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/state/snapshot"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/p2p"
	"github.com/ethereum/go-ethereum/p2p/enode"
)

// brokenDB fails to iterate after the first entry while broken is set.
type brokenDB struct {
	ethdb.Database
	broken atomic.Bool
}

func (db *brokenDB) NewIterator(prefix, start []byte) ethdb.Iterator {
	return &brokenIterator{Iterator: db.Database.NewIterator(prefix, start), broken: db.broken.Load()}
}

type brokenIterator struct {
	ethdb.Iterator
	broken bool
	count  int
}

func (it *brokenIterator) Next() bool {
	it.count++
	return !(it.broken && it.count > 1) && it.Iterator.Next()
}

func (it *brokenIterator) Error() error {
	if it.broken && it.count > 1 {
		return errors.New("broken database")
	}
	return it.Iterator.Error()
}

// serverBackend is a Backend that only serves data.
type serverBackend struct {
	Backend
	BlockChain
	db    state.Database
	snaps *snapshot.Tree
}

func (b *serverBackend) Chain() BlockChain          { return b }
func (b *serverBackend) StateCache() state.Database { return b.db }
func (b *serverBackend) Snapshots() *snapshot.Tree  { return b.snaps }

// Tests that the server sends its empty answer if it can't read all requested entries,
// and not those it read before the failure.
func TestServeFailedReads(t *testing.T) {
	db := &brokenDB{Database: rawdb.NewMemoryDatabase()}
	backend := &serverBackend{db: state.NewDatabase(db)}

	statedb, err := state.New(common.Hash{}, backend.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	contract := common.Address{1}
	for i := byte(1); i <= 3; i++ {
		statedb.SetBalance(common.Address{i}, big.NewInt(1))
		statedb.SetState(contract, common.Hash{i}, common.Hash{i})
	}
	root, err := statedb.Commit(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.db.TrieDB().Commit(root, false, nil); err != nil {
		t.Fatal(err)
	}
	if backend.snaps, err = snapshot.New(db, backend.db.TrieDB(), 1, root, false, true, false); err != nil {
		t.Fatal(err)
	}
	// request sends a request to the server and decodes its answer
	request := func(code, answer uint64, req, res interface{}) {
		t.Helper()
		client, server := p2p.MsgPipe()
		defer client.Close()

		done := make(chan error, 1)
		go func() { done <- handleMessage(backend, newPeer(snap1, p2p.NewPeer(enode.ID{}, "", nil), server)) }()
		if err := p2p.Send(client, code, req); err != nil {
			t.Fatal(err)
		}
		msg, err := client.ReadMsg()
		if err != nil {
			t.Fatal(err)
		}
		if msg.Code != answer {
			t.Fatalf("have message %d, want %d", msg.Code, answer)
		}
		if err := msg.Decode(res); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	for _, broken := range []bool{false, true} {
		db.broken.Store(broken)

		var accounts AccountRangePacket
		request(GetAccountRangeMsg, AccountRangeMsg, &GetAccountRangePacket{ID: 1, Root: root, Limit: common.BytesToHash(bytes.Repeat([]byte{0xff}, 32)), Bytes: 10000}, &accounts)
		if have := len(accounts.Accounts); accounts.ID != 1 || (broken && (have != 0 || len(accounts.Proof) != 0)) || (!broken && have != 3) {
			t.Errorf("broken %v: %d accounts, %d proof nodes", broken, have, len(accounts.Proof))
		}
		var slots StorageRangesPacket
		request(GetStorageRangesMsg, StorageRangesMsg, &GetStorageRangesPacket{ID: 2, Root: root, Accounts: []common.Hash{crypto.Keccak256Hash(contract[:])}, Bytes: 10000}, &slots)
		if have := len(slots.Slots); slots.ID != 2 || (broken && have != 0) || (!broken && (have != 1 || len(slots.Slots[0]) != 3)) {
			t.Errorf("broken %v: slots %v", broken, slots.Slots)
		}
	}
}
