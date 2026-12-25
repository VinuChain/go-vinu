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
	"testing"

	"github.com/ethereum/go-ethereum/params"
)

func TestTransaction(t *testing.T) {
	t.Parallel()

	txt := new(testMatcher)
	txt.skipLoad(`^ttWrongRLP/(TRANSCT__WrongCharAtRLP_\d|RLPWrongData|RLPWrongAddress)\.json`, "invalid hex in the RLP, so the file can't be read")
	// We don't allow more than uint64 in gas amount
	// This is a pseudo-consensus vulnerability, but not in practice
	// because of the gas limit
	txt.skipLoad("^ttGasLimit/TransactionWithGasLimitxPriceOverflow.json", "gas limit above uint64")
	// The tests don't allow gas prices above 256 bits. We decode them, which is not a
	// concern: tx.Cost() uses big.Int, and no account has the balance to pay for it.
	txt.skipLoad(".*TransactionWithGasPriceOverflow.*", "gas price above 256 bits, which geth only rejects later, by the balance check")

	// The nonce is too large for uint64. Not a concern, it means geth won't
	// accept transactions at a certain point in the distant future
	txt.skipLoad("^ttNonce/TransactionWithHighNonce256.json", "nonce above uint64")

	// Values above 256 bits are like gas prices above 256 bits, see there.
	txt.skipLoad("^ttValue/TransactionWithHighValueOverflow.json", "value above 256 bits, which geth only rejects later, by the balance check")
	txt.walk(t, transactionTestDir, func(t *testing.T, name string, test *TransactionTest) {
		cfg := params.MainnetChainConfig
		if err := txt.checkFailure(t, test.Run(cfg)); err != nil {
			t.Error(err)
		}
	})
}
