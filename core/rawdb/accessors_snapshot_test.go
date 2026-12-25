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

package rawdb

import (
	"bytes"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/syndtr/goleveldb/leveldb"
)

// failingReader answers every read with the given results.
type failingReader struct {
	getErr error
	exists bool
	hasErr error
	asked  bool // whether Has was called
}

func (r *failingReader) Get(key []byte) ([]byte, error) { return nil, r.getErr }

func (r *failingReader) Has(key []byte) (bool, error) {
	r.asked = true
	return r.exists, r.hasErr
}

// Tests that a snapshot entry that can't be read is told apart from one that does
// not exist, and that a known "not found" error needs no second lookup.
func TestReadSnapshotEntryErrors(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name  string
		db    failingReader
		fail  bool
		asked bool
	}{
		{"missing in goleveldb", failingReader{getErr: leveldb.ErrNotFound}, false, false},
		{"missing in the node's database", failingReader{getErr: errors.New("not found")}, false, false},
		{"missing with an unknown error", failingReader{getErr: errors.New("no such key")}, false, true},
		{"unreadable", failingReader{getErr: broken, exists: true}, true, true},
		{"unreadable, lookup fails too", failingReader{getErr: broken, hasErr: broken}, true, true},
	}
	for _, test := range tests {
		reads := map[string]func(db *failingReader) ([]byte, error){
			"account": func(db *failingReader) ([]byte, error) { return ReadAccountSnapshot(db, common.Hash{1}) },
			"storage": func(db *failingReader) ([]byte, error) {
				return ReadStorageSnapshot(db, common.Hash{1}, common.Hash{2})
			},
		}
		for kind, read := range reads {
			db := test.db
			data, err := read(&db)
			if data != nil || (err != nil) != test.fail {
				t.Errorf("%s, %s: have %x, %v, want failure: %v", test.name, kind, data, err, test.fail)
			}
			if test.fail && err != broken {
				t.Errorf("%s, %s: have error %v, want %v", test.name, kind, err, broken)
			}
			if db.asked != test.asked {
				t.Errorf("%s, %s: second lookup: %v, want %v", test.name, kind, db.asked, test.asked)
			}
		}
	}
	db := NewMemoryDatabase()
	if data, err := ReadAccountSnapshot(db, common.Hash{1}); data != nil || err != nil {
		t.Errorf("missing account: have %x, %v", data, err)
	}
	WriteAccountSnapshot(db, common.Hash{1}, []byte{1})
	if data, err := ReadAccountSnapshot(db, common.Hash{1}); !bytes.Equal(data, []byte{1}) || err != nil {
		t.Errorf("existing account: have %x, %v", data, err)
	}
}
