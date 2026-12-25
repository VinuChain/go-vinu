// Copyright 2026 The go-ethereum Authors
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
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package snapshot

import (
	"bytes"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/VictoriaMetrics/fastcache"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/trie"
)

var errBroken = errors.New("broken database")

// brokenDB fails to read values and to iterate while broken is set.
type brokenDB struct {
	ethdb.KeyValueStore
	broken bool
}

func (db *brokenDB) Get(key []byte) ([]byte, error) {
	if db.broken {
		return nil, errBroken
	}
	return db.KeyValueStore.Get(key)
}

func (db *brokenDB) NewIterator(prefix, start []byte) ethdb.Iterator {
	it := db.KeyValueStore.NewIterator(prefix, start)
	if db.broken {
		return &brokenIterator{it}
	}
	return it
}

type brokenIterator struct{ ethdb.Iterator }

func (it *brokenIterator) Next() bool   { return false }
func (it *brokenIterator) Error() error { return errBroken }

// Tests that a failed read of the disk layer is an error, also through a diff
// layer, and that its empty result is not cached.
func TestFailedDiskLayerReads(t *testing.T) {
	var (
		acc, slot = common.Hash{1}, common.Hash{2}
		data      = SlimAccountRLP(1, big.NewInt(2), emptyRoot, emptyCode[:])
		db        = &brokenDB{KeyValueStore: memorydb.New(), broken: true}
		base      = &diskLayer{diskdb: db, cache: fastcache.New(500 * 1024)}
		diff      = base.Update(common.Hash{3}, nil, map[common.Hash][]byte{{4}: data}, nil)
	)
	rawdb.WriteAccountSnapshot(db, acc, data)
	rawdb.WriteStorageSnapshot(db, acc, slot, []byte{5})

	for name, layer := range map[string]snapshot{"disk": base, "diff": diff} {
		if blob, err := layer.AccountRLP(acc); err != errBroken {
			t.Errorf("%s: account: have %x, %v", name, blob, err)
		}
		if account, err := layer.Account(acc); err != errBroken {
			t.Errorf("%s: decoded account: have %v, %v", name, account, err)
		}
		if blob, err := layer.Storage(acc, slot); err != errBroken {
			t.Errorf("%s: slot: have %x, %v", name, blob, err)
		}
	}
	db.broken = false
	if blob, err := diff.AccountRLP(acc); err != nil || !bytes.Equal(blob, data) {
		t.Errorf("account after the failure: have %x, %v", blob, err)
	}
	if blob, err := diff.Storage(acc, slot); err != nil || !bytes.Equal(blob, []byte{5}) {
		t.Errorf("slot after the failure: have %x, %v", blob, err)
	}
}

// Tests that an account that can't be decoded is an error instead of a panic.
func TestDamagedAccount(t *testing.T) {
	db := memorydb.New()
	rawdb.WriteAccountSnapshot(db, common.Hash{1}, []byte{1})
	base := &diskLayer{diskdb: db, cache: fastcache.New(500 * 1024)}
	diff := base.Update(common.Hash{3}, nil, map[common.Hash][]byte{{2}: {1}}, nil)

	if account, err := base.Account(common.Hash{1}); err == nil {
		t.Errorf("disk layer: have %v, want an error", account)
	}
	if account, err := diff.Account(common.Hash{2}); err == nil {
		t.Errorf("diff layer: have %v, want an error", account)
	}
}

// Tests that the generator doesn't take a failed read for the end of the entries.
func TestFailedGeneratorReads(t *testing.T) {
	db := &brokenDB{KeyValueStore: memorydb.New(), broken: true}
	rawdb.WriteAccountSnapshot(db, common.Hash{1}, SlimAccountRLP(1, big.NewInt(2), emptyRoot, emptyCode[:]))

	dl := &diskLayer{diskdb: db, triedb: trie.NewDatabase(db)}
	stats := &generatorStats{start: time.Now()}
	if _, err := dl.proveRange(stats, emptyRoot, rawdb.SnapshotAccountPrefix, "account", nil, 128, FullAccountRLP); err != errBroken {
		t.Errorf("range proof: have %v, want %v", err, errBroken)
	}
	keylen := len(rawdb.SnapshotAccountPrefix) + common.HashLength
	if err := wipeKeyRange(db, "account", rawdb.SnapshotAccountPrefix, nil, nil, keylen, nil, false); err != errBroken {
		t.Errorf("wipe: have %v, want %v", err, errBroken)
	}
}

// Tests that the process stops if the slots of a deleted account can't be listed,
// like it does if they can't be deleted.
func TestFailedStorageDeletion(t *testing.T) {
	if os.Getenv("SNAPSHOT_FAILED_DELETION") == "1" {
		log.Root().SetHandler(log.StreamHandler(os.Stderr, log.TerminalFormat(false)))
		base := &diskLayer{
			diskdb: &brokenDB{KeyValueStore: memorydb.New(), broken: true},
			cache:  fastcache.New(500 * 1024),
		}
		diffToDisk(base.Update(common.Hash{3}, map[common.Hash]struct{}{{1}: {}}, nil, nil))
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFailedStorageDeletion$")
	cmd.Env = append(os.Environ(), "SNAPSHOT_FAILED_DELETION=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Failed to iterate storage deletions") {
		t.Errorf("have %v, output %q", err, out)
	}
}
