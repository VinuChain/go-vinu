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
	"sync/atomic"
	"testing"
	"time"

	"github.com/VictoriaMetrics/fastcache"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

var errBroken = errors.New("broken database")

// brokenDB fails to read values while broken is set. It also fails to iterate over
// the given prefix as often as set in failures, without end if that is negative.
type brokenDB struct {
	ethdb.KeyValueStore
	broken   bool
	prefix   []byte
	failures atomic.Int64

	key           []byte // reading it fails as often as set in keyFailures
	keyFailures   atomic.Int64
	writeFailures atomic.Int64 // failures to write a batch with the generator's progress
}

// fails takes one failure off the counter, which has no end if it is negative.
func fails(left *atomic.Int64) bool {
	if left.Load() > 0 {
		left.Add(-1)
		return true
	}
	return left.Load() < 0
}

func (db *brokenDB) Get(key []byte) ([]byte, error) {
	if db.broken || (bytes.Equal(key, db.key) && fails(&db.keyFailures)) {
		return nil, errBroken
	}
	return db.KeyValueStore.Get(key)
}

func (db *brokenDB) NewBatch() ethdb.Batch {
	return &brokenBatch{Batch: db.KeyValueStore.NewBatch(), db: db}
}

type brokenBatch struct {
	ethdb.Batch
	db       *brokenDB
	progress bool // whether it holds the generator's progress
}

func (b *brokenBatch) Put(key, value []byte) error {
	b.progress = b.progress || string(key) == "SnapshotGenerator"
	return b.Batch.Put(key, value)
}

func (b *brokenBatch) Write() error {
	if b.progress && fails(&b.db.writeFailures) {
		return errBroken
	}
	return b.Batch.Write()
}

func (b *brokenBatch) Reset() {
	b.progress = false
	b.Batch.Reset()
}

func (db *brokenDB) NewIterator(prefix, start []byte) ethdb.Iterator {
	it := db.KeyValueStore.NewIterator(prefix, start)
	if bytes.HasPrefix(prefix, db.prefix) && fails(&db.failures) {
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
	db := &brokenDB{KeyValueStore: memorydb.New()}
	db.failures.Store(-1)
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

// captureLogs collects the warnings and errors that are logged until the test ends. The
// returned function counts those logged so far that start with msg.
func captureLogs(t *testing.T) (<-chan string, func(msg string) int) {
	logs := make(chan string, 100)
	old := log.Root().GetHandler()
	log.Root().SetHandler(log.FuncHandler(func(r *log.Record) error {
		if r.Lvl <= log.LvlWarn {
			select {
			case logs <- r.Msg:
			default:
			}
		}
		return nil
	}))
	t.Cleanup(func() { log.Root().SetHandler(old) })

	return logs, func(msg string) (n int) {
		for {
			select {
			case have := <-logs:
				if strings.HasPrefix(have, msg) {
					n++
				}
			default:
				return n
			}
		}
	}
}

// Tests how a whole snapshot generation reacts to failed reads: it tries again a few
// times, then pauses with a message, and completes once the reads work.
func TestGenerateWithFailedReads(t *testing.T) {
	logs, count := captureLogs(t)
	for _, prefix := range [][]byte{rawdb.SnapshotAccountPrefix, rawdb.SnapshotStoragePrefix} {
		// setup returns an unfinished layer whose old entries differ from the trie
		setup := func(failures int64) (*brokenDB, *diskLayer) {
			db := &brokenDB{KeyValueStore: memorydb.New(), prefix: prefix}
			triedb := trie.NewDatabase(db)
			storage := getStorageTrie(3, triedb)
			accounts, _ := trie.NewSecure(common.Hash{}, triedb)
			for name, root := range map[string]common.Hash{"acc-1": storage.Hash(), "acc-2": emptyRoot} {
				blob, _ := rlp.EncodeToBytes(&Account{Balance: big.NewInt(1), Root: root[:], CodeHash: emptyCode[:]})
				accounts.Update([]byte(name), blob)
			}
			root, _ := accounts.Commit(nil)
			triedb.Commit(root, false, nil)

			for _, name := range []string{"acc-2", "acc-3"} {
				rawdb.WriteAccountSnapshot(db, hashData([]byte(name)), SlimAccountRLP(9, big.NewInt(9), emptyRoot, emptyCode[:]))
				rawdb.WriteStorageSnapshot(db, hashData([]byte(name)), common.Hash{1}, []byte{1})
			}
			db.failures.Store(failures)
			return db, &diskLayer{
				diskdb:     db,
				triedb:     triedb,
				root:       root,
				cache:      fastcache.New(500 * 1024),
				genMarker:  []byte{},
				genPending: make(chan struct{}),
				genAbort:   make(chan chan *generatorStats),
			}
		}
		finish := func(db *brokenDB, dl *diskLayer) {
			t.Helper()
			select {
			case <-dl.genPending:
			case <-time.After(10 * time.Second):
				t.Fatalf("prefix %s: generation did not finish", prefix)
			}
			checkSnapRoot(t, dl, dl.root)
			for _, name := range []string{"acc-2", "acc-3"} {
				if blob, err := dl.Storage(hashData([]byte(name)), common.Hash{1}); err != nil || blob != nil {
					t.Errorf("prefix %s: old slot of %s: have %x, %v", prefix, name, blob, err)
				}
			}
			stopGenerator(dl)
		}
		// A short failure is retried
		db, dl := setup(2)
		go dl.generateWithRetries(&generatorStats{start: time.Now()}, 3, time.Millisecond)
		finish(db, dl)
		if n := count("Snapshot generation failed, retrying"); n != 2 {
			t.Errorf("prefix %s: %d retries, want 2", prefix, n)
		}
		// A lasting failure pauses the generation, which stays unfinished
		db, dl = setup(-1)
		stats := &generatorStats{start: time.Now()}
		done := make(chan struct{})
		go func() {
			dl.generateWithRetries(stats, 2, time.Millisecond)
			close(done)
		}()
		retries, paused := 0, false
		for !paused {
			select {
			case msg := <-logs:
				if strings.HasPrefix(msg, "Snapshot generation failed, retrying") {
					retries++
				}
				paused = strings.HasPrefix(msg, "Snapshot generation paused")
			case <-time.After(10 * time.Second):
				t.Fatalf("prefix %s: generation did not pause", prefix)
			}
		}
		if retries != 2 {
			t.Errorf("prefix %s: %d retries before the pause, want 2", prefix, retries)
		}
		if _, err := dl.AccountRLP(common.HexToHash("0xff")); err != ErrNotCoveredYet {
			t.Errorf("prefix %s: read during the pause: %v", prefix, err)
		}
		select {
		case <-dl.genPending:
			t.Errorf("prefix %s: paused generation counts as finished", prefix)
		default:
		}
		if have := stopGenerator(dl); have != stats {
			t.Errorf("prefix %s: paused generation returned %v on abort", prefix, have)
		}
		<-done
		if stats.accounts != 0 || stats.slots != 0 {
			t.Errorf("prefix %s: statistics count unsaved entries: %+v", prefix, stats)
		}
		// It completes after a restart, once reads work again
		db.failures.Store(0)
		go dl.generate(stats)
		finish(db, dl)

		// An abort also ends the wait before a retry
		_, dl = setup(-1)
		go dl.generateWithRetries(&generatorStats{start: time.Now()}, 1, time.Hour)
		if stopGenerator(dl) == nil {
			t.Errorf("prefix %s: aborted generation counts as finished", prefix)
		}
		count("")
	}
}

// Tests that a snapshot is also generated if the root of a trie can't be read, or the
// last batch can't be written, for a short time. If that lasts, the generator pauses.
func TestGenerateWithFailedRootsAndWrites(t *testing.T) {
	logs, count := captureLogs(t)

	setup := func() (*brokenDB, *diskLayer, common.Hash) {
		db := &brokenDB{KeyValueStore: memorydb.New()}
		triedb := trie.NewDatabase(db)
		storage := getStorageTrie(3, triedb)
		accounts, _ := trie.NewSecure(common.Hash{}, triedb)
		blob, _ := rlp.EncodeToBytes(&Account{Balance: big.NewInt(1), Root: storage.Hash().Bytes(), CodeHash: emptyCode[:]})
		accounts.Update([]byte("acc-1"), blob)
		root, _ := accounts.Commit(nil)
		triedb.Commit(storage.Hash(), false, nil)
		triedb.Commit(root, false, nil)

		return db, &diskLayer{
			diskdb:     db,
			triedb:     trie.NewDatabase(db),
			root:       root,
			cache:      fastcache.New(500 * 1024),
			genMarker:  []byte{},
			genPending: make(chan struct{}),
			genAbort:   make(chan chan *generatorStats, 1),
		}, storage.Hash()
	}
	for name, breakDB := range map[string]func(db *brokenDB, root, storage common.Hash, failures int64){
		"account root": func(db *brokenDB, root, storage common.Hash, failures int64) {
			db.key = root.Bytes()
			db.keyFailures.Store(failures)
		},
		"storage root": func(db *brokenDB, root, storage common.Hash, failures int64) {
			db.key = storage.Bytes()
			db.keyFailures.Store(failures)
		},
		"last write": func(db *brokenDB, root, storage common.Hash, failures int64) {
			db.writeFailures.Store(failures)
		},
	} {
		// A short failure is retried
		db, dl, storage := setup()
		breakDB(db, dl.root, storage, 1)
		go dl.generateWithRetries(&generatorStats{start: time.Now()}, 1, time.Millisecond)
		select {
		case <-dl.genPending:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: generation did not finish", name)
		}
		checkSnapRoot(t, dl, dl.root)
		stopGenerator(dl)
		if n := count("Snapshot generation failed, retrying"); n != 1 {
			t.Errorf("%s: %d retries, want 1", name, n)
		}
		// A lasting failure pauses the generation, and says so
		db, dl, storage = setup()
		breakDB(db, dl.root, storage, -1)
		go dl.generateWithRetries(&generatorStats{start: time.Now()}, 0, 0)
		select {
		case msg := <-logs:
			if !strings.HasPrefix(msg, "Snapshot generation paused") {
				t.Errorf("%s: logged %q", name, msg)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: generation did not pause", name)
		}
		if stats := stopGenerator(dl); stats == nil || stats.accounts != 0 || stats.slots != 0 {
			t.Errorf("%s: statistics of the paused generation: %+v", name, stats)
		}
	}
	// If the progress can't be saved for an abort, the statistics don't count it
	db, dl, _ := setup()
	db.writeFailures.Store(-1)
	abort := make(chan *generatorStats, 1)
	dl.genAbort <- abort
	dl.generateWithRetries(&generatorStats{start: time.Now()}, 1, time.Hour)
	if stats := <-abort; stats == nil || stats.accounts != 0 || stats.slots != 0 {
		t.Errorf("statistics of the aborted generation: %+v", stats)
	}
}

// stopGenerator aborts the generator and returns its answer, nil if it was finished.
func stopGenerator(dl *diskLayer) *generatorStats {
	abort := make(chan *generatorStats)
	dl.genAbort <- abort
	return <-abort
}

// Tests that the iterators of a snapshot report a failed read of the disk layer.
func TestFailedIteration(t *testing.T) {
	var (
		acc, slot = common.Hash{1}, common.Hash{2}
		data      = SlimAccountRLP(1, big.NewInt(2), emptyRoot, emptyCode[:])
		db        = &brokenDB{KeyValueStore: memorydb.New()}
		base      = &diskLayer{diskdb: db, root: common.Hash{0xa}, cache: fastcache.New(500 * 1024)}
		snaps     = &Tree{layers: map[common.Hash]snapshot{base.root: base}}
		head      = common.Hash{0xb}
	)
	rawdb.WriteAccountSnapshot(db, acc, data)
	rawdb.WriteStorageSnapshot(db, acc, slot, []byte{5})
	if err := snaps.Update(head, base.root, nil, map[common.Hash][]byte{{4}: data}, map[common.Hash]map[common.Hash][]byte{acc: {{6}: {7}}}); err != nil {
		t.Fatal(err)
	}
	// walk returns the number of entries and the error of every kind of iterator
	walk := func() map[string][2]interface{} {
		result := make(map[string][2]interface{})
		run := func(name string, it Iterator, err error) {
			if err != nil {
				t.Fatal(err)
			}
			defer it.Release()
			n := 0
			for it.Next() {
				n++
			}
			result[name] = [2]interface{}{n, it.Error()}
		}
		run("disk accounts", base.AccountIterator(common.Hash{}), nil)
		it, _ := base.StorageIterator(acc, common.Hash{})
		run("disk slots", it, nil)
		accIt, err := snaps.AccountIterator(head, common.Hash{})
		run("accounts", accIt, err)
		slotIt, err := snaps.StorageIterator(head, acc, common.Hash{})
		run("slots", slotIt, err)
		return result
	}
	for name, have := range walk() {
		want := 2
		if strings.HasPrefix(name, "disk") {
			want = 1
		}
		if have[0] != want || have[1] != nil {
			t.Errorf("healthy, %s: have %v", name, have)
		}
	}
	db.failures.Store(-1)
	for name, have := range walk() {
		if have[0] != 0 || have[1] != errBroken {
			t.Errorf("broken, %s: have %v", name, have)
		}
	}
	if err := snaps.Verify(head); err != errBroken {
		t.Errorf("verify: have %v, want %v", err, errBroken)
	}
	// A layer that fails in the middle ends the iteration too
	db.failures.Store(0)
	fi := &fastIterator{account: true, iterators: weightedIterators{
		{it: &failAfterOne{}, priority: 0},
		{it: base.AccountIterator(common.Hash{}), priority: 1},
	}}
	fi.init()
	if !fi.Next() || fi.Error() != nil {
		t.Fatalf("first entry: %v", fi.Error())
	}
	if fi.Next() || fi.Error() != errBroken {
		t.Errorf("after the failure: have %v, want %v", fi.Error(), errBroken)
	}
	fi.Release()
}

// failAfterOne is an account iterator that fails after its first entry.
type failAfterOne struct{ steps int }

func (it *failAfterOne) Next() bool        { it.steps++; return it.steps == 1 }
func (it *failAfterOne) Hash() common.Hash { return common.Hash{} }
func (it *failAfterOne) Account() []byte   { return []byte{1} }
func (it *failAfterOne) Release()          {}

func (it *failAfterOne) Error() error {
	if it.steps > 1 {
		return errBroken
	}
	return nil
}

// Tests that the process stops if the slots of a deleted account can't be listed,
// like it does if they can't be deleted.
func TestFailedStorageDeletion(t *testing.T) {
	if os.Getenv("SNAPSHOT_FAILED_DELETION") == "1" {
		log.Root().SetHandler(log.StreamHandler(os.Stderr, log.TerminalFormat(false)))
		db := &brokenDB{KeyValueStore: memorydb.New()}
		db.failures.Store(-1)
		base := &diskLayer{diskdb: db, cache: fastcache.New(500 * 1024)}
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
