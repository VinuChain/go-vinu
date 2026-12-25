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
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// usedTestDirs are the folders whose files are run by a test in this package.
var usedTestDirs = []string{
	blockTestDir,
	legacyBlockTestDir,
	stateTestDir,
	legacyStateTestDir,
	transactionTestDir,
	rlpTestDir,
	difficultyTestDir,
}

// unusedTestDirs are the folders that no test in this package reads, with the reason.
var unusedTestDirs = map[string]string{
	filepath.Join(baseDir, "ABITests"):                                 "no test here for the contract ABI",
	filepath.Join(baseDir, "GenesisTests"):                             "no test here for genesis files",
	filepath.Join(baseDir, "KeyStoreTests"):                            "no test here for key files",
	filepath.Join(baseDir, "PoWTests"):                                 "no test here for proof of work",
	filepath.Join(baseDir, "TrieTests"):                                "no test here for tries",
	filepath.Join(baseDir, "LegacyTests", "Constantinople", "VMTests"): "old format, GeneralStateTests/VMTests replaces it",
	filepath.Join(baseDir, "JSONSchema"):                               "describes the file formats",
	filepath.Join(baseDir, "ansible"):                                  "tools",
	filepath.Join(baseDir, "docs"):                                     "documentation",
	filepath.Join(baseDir, "src"):                                      "sources of the tests",
}

// TestDataFolders fails if the test data has a folder that is neither used nor listed as
// unused, so that new tests can't be missed when the data is updated.
func TestDataFolders(t *testing.T) {
	if _, err := os.Stat(blockTestDir); os.IsNotExist(err) && !requireTestData {
		t.Skip("missing test files")
	}
	found := make(map[string]bool)
	checkTestDataFolders(t, baseDir, found)
	for _, dir := range usedTestDirs {
		if !found[dir] {
			t.Errorf("%s does not exist", dir)
		}
	}
	for dir := range unusedTestDirs {
		if !found[dir] {
			t.Errorf("%s does not exist, remove it from the list", dir)
		}
	}
}

func checkTestDataFolders(t *testing.T, parent string, found map[string]bool) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if reason := unusedTestDirs[dir]; reason != "" {
			found[dir] = true
			t.Run(filepath.ToSlash(dir), func(t *testing.T) {
				t.Skipf("%d files: %s", countTestFiles(dir), reason)
			})
			continue
		}
		known := false
		for _, used := range usedTestDirs {
			if used == dir {
				known, found[dir] = true, true
			} else if strings.HasPrefix(used, dir+string(filepath.Separator)) {
				known = true
				checkTestDataFolders(t, dir, found)
				break
			}
		}
		if !known {
			t.Errorf("no test reads %s: add a test, or a reason to unusedTestDirs", dir)
		}
	}
}
