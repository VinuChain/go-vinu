// Copyright 2015 The go-ethereum Authors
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
	"regexp"
	"testing"
)

func TestBlockchain(t *testing.T) {
	t.Parallel()

	bt := new(testMatcher)

	// Slow tests
	bt.slow(`.*bcExploitTest/DelegateCallSpam.json`)
	bt.slow(`.*bcExploitTest/ShanghaiLove.json`)
	bt.slow(`.*bcExploitTest/SuicideIssue.json`)
	bt.slow(`.*/bcForkStressTest/`)
	bt.slow(`.*/bcGasPricerTest/RPC_API_Test.json`)
	bt.slow(`.*/bcWalletTest/`)

	// Most state tests also exist as block tests in the GeneralStateTests folder. They run
	// in both forms, because block tests cover things like the receipt root as well.
	bt.skipLoad(`^GeneralStateTests/stTimeConsuming/CALLBlake2f_MaxRounds`, "takes more than 4 minutes")
	bt.walk(t, blockTestDir, runBlockTest(bt, ""))
}

// TestLegacyBlockchain runs the block tests made before Istanbul. Apart from
// sloadGasCost in TestBlockchain, only these cover ordinary blocks under the rules from
// Frontier to Constantinople, such as their block rewards and receipts.
func TestLegacyBlockchain(t *testing.T) {
	t.Parallel()

	bt := new(testMatcher)
	bt.skipLoad(`^GeneralStateTests/`, "TestState runs the state tests that these are made from")
	// Some of these old tests don't name the expected error, or how the blocks are sealed.
	bt.walk(t, legacyBlockTestDir, runBlockTest(bt, `^InvalidBlocks/bcForgedTest/(bcForkBlockTest|bcForkUncle|bcInvalidRLPTest)\.json`))
}

// runBlockTest returns the function that runs a block test. The pattern incomplete matches the
// tests that don't have to pass checkComplete.
func runBlockTest(bt *testMatcher, incomplete string) func(t *testing.T, name string, test *BlockTest) {
	return func(t *testing.T, name string, test *BlockTest) {
		if incomplete == "" || !regexp.MustCompile(incomplete).MatchString(name) {
			if err := test.checkComplete(); err != nil {
				t.Fatal(err)
			}
		}
		if err := bt.checkFailure(t, test.Run(false)); err != nil {
			t.Errorf("test without snapshotter failed: %v", err)
		}
		if err := bt.checkFailure(t, test.Run(true)); err != nil {
			t.Errorf("test with snapshotter failed: %v", err)
		}
	}
}
