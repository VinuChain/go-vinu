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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
)

// The checkFormat methods fail if a test has a field that isn't listed here, or lacks one
// that the test needs. Otherwise a test in a newer format can pass without checking
// anything: an invalid transaction, block or RLP value that can't even be found in the file
// looks like one that was correctly rejected.
//
// Fields that the tests in this package don't use are listed as optional.
//
// The accounts in pre aren't checked. An account field with another name would be ignored,
// but that changes the state root that every state test compares, and the genesis hash that
// every block test compares.

func (*StateTest) checkFormat(in json.RawMessage) error {
	test, err := checkFields(in, "env pre transaction post", "_info")
	if err != nil {
		return err
	}
	env, err := checkFields(test["env"], "currentCoinbase currentDifficulty currentGasLimit currentNumber currentTimestamp", "currentBaseFee previousHash")
	if err != nil {
		return fmt.Errorf("env: %v", err)
	}
	tx, err := checkFields(test["transaction"], "data gasLimit nonce secretKey to value", "accessLists gasPrice maxFeePerGas maxPriorityFeePerGas")
	if err != nil {
		return fmt.Errorf("transaction: %v", err)
	}
	if isEmpty(tx["secretKey"]) {
		return errors.New("transaction: no secret key")
	}
	if tx["gasPrice"] == nil && (tx["maxFeePerGas"] == nil || tx["maxPriorityFeePerGas"] == nil) {
		return errors.New("transaction: no gas price")
	}
	post, err := objectFields(test["post"])
	if err != nil {
		return fmt.Errorf("post: %v", err)
	}
	if len(post) == 0 {
		return errors.New("post: no rule set")
	}
	for fork, in := range post {
		// Run fails if it doesn't know the rule set.
		config, _, err := GetChainConfig(fork)
		if err == nil && config.IsLondon(new(big.Int)) && env["currentBaseFee"] == nil {
			return fmt.Errorf("env: no base fee for %s", fork)
		}
		var results []json.RawMessage
		if err := json.Unmarshal(in, &results); err != nil {
			return fmt.Errorf("post: %s: %v", fork, err)
		}
		if len(results) == 0 {
			return fmt.Errorf("post: no result for %s", fork)
		}
		for _, result := range results {
			fields, err := checkFields(result, "hash indexes logs", "expectException txbytes")
			if err != nil {
				return fmt.Errorf("post: %s: %v", fork, err)
			}
			if isEmpty(fields["txbytes"]) || (fields["expectException"] != nil && fields["txbytes"] == nil) {
				return fmt.Errorf("post: %s: no txbytes", fork)
			}
			if _, err := checkFields(fields["indexes"], "data gas value", ""); err != nil {
				return fmt.Errorf("post: %s: indexes: %v", fork, err)
			}
		}
	}
	return nil
}

func (*BlockTest) checkFormat(in json.RawMessage) error {
	const header = "bloom coinbase difficulty extraData gasLimit gasUsed hash mixHash nonce number parentHash receiptTrie stateRoot timestamp transactionsTrie uncleHash"

	// Run fails if it doesn't know the network or the sealEngine, see also checkComplete.
	// The state root in the headers covers postStateHash.
	test, err := checkFields(in, "blocks genesisBlockHeader lastblockhash network pre", "_info genesisRLP postState postStateHash sealEngine")
	if err != nil {
		return err
	}
	if test["postState"] == nil && test["postStateHash"] == nil {
		return errors.New("no post state")
	}
	if _, err := checkFields(test["genesisBlockHeader"], header, "baseFeePerGas"); err != nil {
		return fmt.Errorf("genesisBlockHeader: %v", err)
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(test["blocks"], &blocks); err != nil {
		return fmt.Errorf("blocks: %v", err)
	}
	if len(blocks) == 0 {
		return errors.New("no blocks")
	}
	for i, b := range blocks {
		// A block without a header has to be rejected.
		block, err := checkFields(b, "rlp", "blockHeader blocknumber chainname expectException* transactionSequence transactions uncleHeaders")
		if err != nil {
			return fmt.Errorf("block %d: %v", i, err)
		}
		if isEmpty(block["rlp"]) {
			return fmt.Errorf("block %d: empty rlp", i)
		}
		if block["blockHeader"] != nil {
			if _, err := checkFields(block["blockHeader"], header, "baseFeePerGas"); err != nil {
				return fmt.Errorf("block %d: blockHeader: %v", i, err)
			}
		}
	}
	return nil
}

func (*TransactionTest) checkFormat(in json.RawMessage) error {
	const forks = "Frontier Homestead EIP150 EIP158 Byzantium Constantinople ConstantinopleFix Istanbul"

	test, err := checkFields(in, "rlp "+forks, "_info")
	if err != nil {
		return err
	}
	if isEmpty(test["rlp"]) {
		return errors.New("empty rlp")
	}
	for _, fork := range strings.Fields(forks) {
		// Run fails if there is only one of them.
		if _, err := checkFields(test[fork], "", "hash sender"); err != nil {
			return fmt.Errorf("%s: %v", fork, err)
		}
	}
	return nil
}

func (*RLPTest) checkFormat(in json.RawMessage) error {
	test, err := checkFields(in, "in out", "")
	if err != nil {
		return err
	}
	// The quotes make no difference here.
	if len(test["out"])%2 != 0 {
		return errors.New("out has an odd number of digits")
	}
	return nil
}

func (*DifficultyTest) checkFormat(in json.RawMessage) error {
	_, err := checkFields(in, "currentBlockNumber currentDifficulty currentTimestamp parentDifficulty parentTimestamp", "parentUncles")
	return err
}

// checkFields returns the fields of a JSON object. It fails if a required field is missing,
// or if there is a field that is neither required nor optional. The names are separated by
// spaces. No field may be null. An optional name that ends with * stands for all fields that start with it.
func checkFields(in json.RawMessage, required, optional string) (map[string]json.RawMessage, error) {
	fields, err := objectFields(in)
	if err != nil {
		return nil, err
	}
	var problems []string
	known := make(map[string]bool)
	for _, name := range strings.Fields(required) {
		known[name] = true
		if fields[name] == nil {
			problems = append(problems, "missing field "+name)
		}
	}
	var prefixes []string
	for _, name := range strings.Fields(optional) {
		if strings.HasSuffix(name, "*") {
			prefixes = append(prefixes, strings.TrimSuffix(name, "*"))
		} else {
			known[name] = true
		}
	}
	for name, value := range fields {
		if string(value) == "null" {
			problems = append(problems, "no value for "+name)
		}
		ok := known[name]
		for _, prefix := range prefixes {
			ok = ok || strings.HasPrefix(name, prefix)
		}
		if !ok {
			problems = append(problems, "unknown field "+name)
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, errors.New(strings.Join(problems, ", "))
	}
	return fields, nil
}

// objectFields returns the fields of a JSON object. It fails if a name occurs twice, because
// the first value would be ignored.
func objectFields(in json.RawMessage) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(in))
	if start, err := dec.Token(); err != nil {
		return nil, err
	} else if start != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if _, ok := fields[name.(string)]; ok {
			return nil, fmt.Errorf("field %s occurs twice", name)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields[name.(string)] = value
	}
	return fields, nil
}

// isEmpty returns whether a JSON value is a string without any data.
func isEmpty(in json.RawMessage) bool {
	return string(in) == `""` || string(in) == `"0x"`
}
