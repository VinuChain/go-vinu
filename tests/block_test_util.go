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

// Package tests implements execution of Ethereum JSON tests.
package tests

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/consensus"
	"github.com/ethereum/go-ethereum/consensus/ethash"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

// A BlockTest checks handling of entire blocks.
type BlockTest struct {
	json btJSON
}

// UnmarshalJSON implements json.Unmarshaler interface.
func (t *BlockTest) UnmarshalJSON(in []byte) error {
	return json.Unmarshal(in, &t.json)
}

type btJSON struct {
	Blocks     []btBlock             `json:"blocks"`
	Genesis    btHeader              `json:"genesisBlockHeader"`
	Pre        core.GenesisAlloc     `json:"pre"`
	Post       core.GenesisAlloc     `json:"postState"`
	BestBlock  common.UnprefixedHash `json:"lastblockhash"`
	Network    string                `json:"network"`
	SealEngine string                `json:"sealEngine"`
}

type btBlock struct {
	BlockHeader  *btHeader
	Rlp          string
	UncleHeaders []*btHeader
	// The names of the expected errors, by the end of the field's name: empty or ALL for
	// every network, otherwise the name of the network.
	expectException map[string]string
}

func (b *btBlock) UnmarshalJSON(in []byte) error {
	type fields btBlock // without this method
	if err := json.Unmarshal(in, (*fields)(b)); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(in, &all); err != nil {
		return err
	}
	b.expectException = make(map[string]string)
	for name, value := range all {
		if !strings.HasPrefix(name, "expectException") {
			continue
		}
		var want string
		if err := json.Unmarshal(value, &want); err != nil {
			return err
		}
		b.expectException[strings.TrimPrefix(name, "expectException")] = want
	}
	return nil
}

// wantError returns the name of the error that a block has to be rejected with. It is empty
// if the test doesn't name one.
func (t *BlockTest) wantError(b *btBlock) string {
	for _, network := range []string{"", "ALL", t.json.Network} {
		if want := b.expectException[network]; want != "" {
			return want
		}
	}
	return ""
}

// checkComplete fails if the test doesn't say how the blocks are sealed, or which error an
// invalid block is rejected with.
func (t *BlockTest) checkComplete() error {
	if t.json.SealEngine == "" {
		return errors.New("no seal engine")
	}
	for i := range t.json.Blocks {
		if b := &t.json.Blocks[i]; (b.BlockHeader == nil) != (t.wantError(b) != "") {
			return fmt.Errorf("block %d: needs either a header or an expected error", i)
		}
	}
	return nil
}

// blockErrors has the names of errors in the tests, and what geth's errors for them start
// with. Both are regular expressions. If there is more than one error for a name, geth finds
// another fault first in some of the blocks. The names of the RLP errors also have the field
// with the wrong value, which isn't compared.
var blockErrors = []struct{ names, errors string }{
	{`ExtraDataIncorrectDAO`, `bad DAO pro-fork extra-data`},
	{`ExtraDataTooBig`, `extra-data too long`},
	{`InvalidBlockNonce`, `invalid mix digest`},
	{`InvalidDifficulty`, `invalid difficulty`},
	{`InvalidDifficulty_TooLarge`, `invalid difficulty|unknown ancestor`},
	{`InvalidGasLimit`, `invalid gas limit|invalid gasLimit`},
	{`InvalidGasLimit2`, `invalid gas limit|invalid baseFee before fork`},
	{`InvalidGasUsed`, `invalid gas used|invalid Ethereum receipt root`},
	{`InvalidLogBloom`, `invalid bloom`},
	{`InvalidNumber`, `invalid block number`},
	{`InvalidReceiptsStateRoot`, `invalid Ethereum receipt root`},
	{`InvalidStateRoot`, `invalid merkle root`},
	{`InvalidTimestamp(OlderParent)?`, `timestamp older than parent`},
	{`InvalidTransactionsRoot|TRANSACTION_VALUE_TOO(LARGE|SHORT)`, `transaction root hash mismatch`},
	{`TooMuchGasUsed`, `invalid gasUsed`},
	{`UnknownParent2?`, `unknown ancestor`},

	{`InvalidUnclesHash`, `uncle root hash mismatch`},
	{`InvalidUncleParentHash`, `uncle's parent is not ancestor|uncle is ancestor`},
	{`TooManyUncles`, `too many uncles`},
	{`UncleInChain`, `duplicate uncle|uncle is ancestor`},
	{`UncleIsAncestor`, `uncle is ancestor`},
	{`UncleIsBrother`, `duplicate uncle|uncle's parent is not ancestor`},
	{`UncleParentIsNotAncestor|UncleTooOld`, `uncle's parent is not ancestor`},

	{`1559BlockImportImpossible_BaseFeeWrong`, `invalid baseFee: have`},
	{`1559BlockImportImpossible_HeaderIsLegacy`, `invalid baseFee before fork`},
	{`1559BlockImportImpossible_TargetGas(High|Low)`, `invalid gas limit`},
	{`LegacyBlockImportImpossible2?`, `header is missing baseFee`},

	{`BlockGasLimitReached`, `could not apply tx .*: gas limit reached`},
	{`IntrinsicGas`, `could not apply tx .*: intrinsic gas too low`},
	{`InvalidTransactionVRS`, `could not apply tx .*: invalid transaction v, r, s values`},

	{`RLP_ELEMENT_LARGER_CONTAININGLIST_(OVER|UNDER)SIZE`, `rlp: element is larger than containing list`},
	{`RLP_ExpectedInputList_(EXTBLOCK|HEADER_.*|TRANSACTION_.*)`, `rlp: expected input list`},
	{`RLP_ExpectedInputList_TXDATA_.*`, `transaction type not supported`},
	{`RLP_ExpectedInputString_.*`, `rlp: expected input string or byte`},
	{`RLP_InputContainsMoreThanOneValue`, `rlp: input contains more than one value`},
	{`RLP_InputList_TooManyElements_HEADER_.*`, `rlp: element is larger than containing list`},
	{`RLP_InputList_TooManyElements_TXDATA_.*`, `rlp: input list has too many elements`},
	{`RLP_InputString_TooLong_.*`, `rlp: input string too long`},
	{`RLP_InputString_TooShort_.*`, `rlp: input string too short`},
	{`RLP_NonCanonicalINT_LeadingZeros_.*`, `rlp: non-canonical integer`},
	{`RLP_NonCanonical_SizeInfo_.*`, `rlp: non-canonical size information`},
	{`RLP_VALUESIZE_MORE_AVAILABLEINPUTLENGTH`, `rlp: value size exceeds available input length`},
}

// checkRejection fails if an invalid block was rejected with another error than expected.
func (t *BlockTest) checkRejection(b *btBlock, err error) error {
	name := t.wantError(b)
	if name == "" {
		return nil // see checkComplete
	}
	for _, e := range blockErrors {
		if matched, _ := regexp.MatchString("^("+e.names+")$", name); matched {
			if matched, _ := regexp.MatchString("^("+e.errors+")", err.Error()); matched {
				return nil
			}
			return fmt.Errorf("wrong error: got %q, want %s", err, name)
		}
	}
	return fmt.Errorf("unknown expected error %s, got %q", name, err)
}

//go:generate gencodec -type btHeader -field-override btHeaderMarshaling -out gen_btheader.go

type btHeader struct {
	Bloom            types.Bloom
	Coinbase         common.Address
	MixHash          common.Hash
	Nonce            types.BlockNonce
	Number           *big.Int
	Hash             common.Hash
	ParentHash       common.Hash
	ReceiptTrie      common.Hash
	StateRoot        common.Hash
	TransactionsTrie common.Hash
	UncleHash        common.Hash
	ExtraData        []byte
	Difficulty       *big.Int
	GasLimit         uint64
	GasUsed          uint64
	Timestamp        uint64
	BaseFeePerGas    *big.Int
}

type btHeaderMarshaling struct {
	ExtraData     hexutil.Bytes
	Number        *math.HexOrDecimal256
	Difficulty    *math.HexOrDecimal256
	GasLimit      math.HexOrDecimal64
	GasUsed       math.HexOrDecimal64
	Timestamp     math.HexOrDecimal64
	BaseFeePerGas *math.HexOrDecimal256
}

func (t *BlockTest) Run(snapshotter bool) error {
	config, ok := Forks[t.json.Network]
	if !ok {
		return UnsupportedForkError{t.json.Network}
	}

	// import pre accounts & construct test genesis block & state root
	db := rawdb.NewMemoryDatabase()
	gblock, err := t.genesis(config).Commit(db)
	if err != nil {
		return err
	}
	if gblock.Hash() != t.json.Genesis.Hash {
		return fmt.Errorf("genesis block hash doesn't match test: computed=%x, test=%x", gblock.Hash().Bytes()[:6], t.json.Genesis.Hash[:6])
	}
	if gblock.Root() != t.json.Genesis.StateRoot {
		return fmt.Errorf("genesis block state root does not match test: computed=%x, test=%x", gblock.Root().Bytes()[:6], t.json.Genesis.StateRoot[:6])
	}
	var engine consensus.Engine
	switch t.json.SealEngine {
	case "NoProof", "":
		engine = ethash.NewFaker()
	case "Ethash":
		engine = ethash.NewShared()
	default:
		// Every block without a valid proof of work would be rejected, whatever it tests.
		return fmt.Errorf("unknown seal engine %q", t.json.SealEngine)
	}
	cache := &core.CacheConfig{TrieCleanLimit: 0}
	if snapshotter {
		cache.SnapshotLimit = 1
		cache.SnapshotWait = true
	}
	chain, err := core.NewBlockChain(db, cache, config, engine, vm.Config{}, nil, nil)
	if err != nil {
		return err
	}
	defer chain.Stop()
	chain.SetValidator(&ethereumValidator{chain.Validator()})

	validBlocks, err := t.insertBlocks(chain)
	if err != nil {
		return err
	}
	cmlast := chain.CurrentBlock().Hash()
	if common.Hash(t.json.BestBlock) != cmlast {
		return fmt.Errorf("last block hash validation mismatch: want: %x, have: %x", t.json.BestBlock, cmlast)
	}
	newDB, err := chain.State()
	if err != nil {
		return err
	}
	if err = t.validatePostState(newDB); err != nil {
		return fmt.Errorf("post state validation failed: %v", err)
	}
	// Cross-check the snapshot-to-hash against the trie hash
	if snapshotter {
		if err := chain.Snapshots().Verify(chain.CurrentBlock().Root()); err != nil {
			return err
		}
	}
	return t.validateImportedHeaders(chain, validBlocks)
}

// ethereumValidator checks the receipt root of a block as Ethereum computes it.
// VinuChain receipts have an extra FeeRefund field, so their own root never matches
// the test data once a block has a transaction. Everything else, including the state
// root, is left to the chain's own validator.
type ethereumValidator struct {
	core.Validator
}

func (v *ethereumValidator) ValidateState(block *types.Block, statedb *state.StateDB, receipts types.Receipts, usedGas uint64) error {
	header := block.Header()
	if root := types.DeriveSha(ethereumReceipts(receipts), trie.NewStackTrie(nil)); root != header.ReceiptHash {
		return fmt.Errorf("invalid Ethereum receipt root hash (remote: %x local: %x)", header.ReceiptHash, root)
	}
	header.ReceiptHash = types.DeriveSha(receipts, trie.NewStackTrie(nil))
	return v.Validator.ValidateState(block.WithSeal(header), statedb, receipts, usedGas)
}

// ethereumReceipts encodes receipts without VinuChain's FeeRefund field.
type ethereumReceipts types.Receipts

func (rs ethereumReceipts) Len() int { return len(rs) }

func (rs ethereumReceipts) EncodeIndex(i int, w *bytes.Buffer) {
	r := rs[i]
	status := r.PostState
	if len(status) == 0 && r.Status == types.ReceiptStatusSuccessful {
		status = []byte{1}
	}
	if r.Type != types.LegacyTxType {
		w.WriteByte(r.Type)
	}
	rlp.Encode(w, []interface{}{status, r.CumulativeGasUsed, r.Bloom, r.Logs})
}

func (t *BlockTest) genesis(config *params.ChainConfig) *core.Genesis {
	return &core.Genesis{
		Config:     config,
		Nonce:      t.json.Genesis.Nonce.Uint64(),
		Timestamp:  t.json.Genesis.Timestamp,
		ParentHash: t.json.Genesis.ParentHash,
		ExtraData:  t.json.Genesis.ExtraData,
		GasLimit:   t.json.Genesis.GasLimit,
		GasUsed:    t.json.Genesis.GasUsed,
		Difficulty: t.json.Genesis.Difficulty,
		Mixhash:    t.json.Genesis.MixHash,
		Coinbase:   t.json.Genesis.Coinbase,
		Alloc:      t.json.Pre,
		BaseFee:    t.json.Genesis.BaseFeePerGas,
	}
}

/* See https://github.com/ethereum/tests/wiki/Blockchain-Tests-II

   Whether a block is valid or not is a bit subtle, it's defined by presence of
   blockHeader, transactions and uncleHeaders fields. If they are missing, the block is
   invalid and we must verify that we do not accept it.

   Since some tests mix valid and invalid blocks we need to check this for every block.

   If a block is invalid it does not necessarily fail the test, if it's invalidness is
   expected we are expected to ignore it and continue processing and then validate the
   post state.
*/
func (t *BlockTest) insertBlocks(blockchain *core.BlockChain) ([]btBlock, error) {
	validBlocks := make([]btBlock, 0)
	// insert the test blocks, which will execute all transactions
	for bi, b := range t.json.Blocks {
		data, err := hexutil.Decode(b.Rlp)
		if err != nil {
			// This is a fault in the test, and not an invalid block.
			return nil, fmt.Errorf("block (index %d) has no valid hex: %v", bi, err)
		}
		cb := new(types.Block)
		if err := rlp.DecodeBytes(data, cb); err != nil {
			if b.BlockHeader == nil {
				if err := t.checkRejection(&b, err); err != nil {
					return nil, fmt.Errorf("block (index %d): %v", bi, err)
				}
				continue // OK - block is supposed to be invalid, continue with next block
			} else {
				return nil, fmt.Errorf("block RLP decoding failed when expected to succeed: %v", err)
			}
		}
		// RLP decoding worked, try to insert into chain:
		blocks := types.Blocks{cb}
		i, err := blockchain.InsertChain(blocks)
		if err != nil {
			if b.BlockHeader == nil {
				if err := t.checkRejection(&b, err); err != nil {
					return nil, fmt.Errorf("block (index %d): %v", bi, err)
				}
				continue // OK - block is supposed to be invalid, continue with next block
			} else {
				return nil, fmt.Errorf("block #%v insertion into chain failed: %v", blocks[i].Number(), err)
			}
		}
		if b.BlockHeader == nil {
			if data, err := json.MarshalIndent(cb.Header(), "", "  "); err == nil {
				fmt.Fprintf(os.Stderr, "block (index %d) insertion should have failed due to: %v:\n%v\n",
					bi, t.wantError(&b), string(data))
			}
			return nil, fmt.Errorf("block (index %d) insertion should have failed due to: %v",
				bi, t.wantError(&b))
		}

		// validate RLP decoding by checking all values against test file JSON
		if err = validateHeader(b.BlockHeader, cb.Header()); err != nil {
			return nil, fmt.Errorf("deserialised block header validation failed: %v", err)
		}
		validBlocks = append(validBlocks, b)
	}
	return validBlocks, nil
}

func validateHeader(h *btHeader, h2 *types.Header) error {
	if h.Bloom != h2.Bloom {
		return fmt.Errorf("bloom: want: %x have: %x", h.Bloom, h2.Bloom)
	}
	if h.Coinbase != h2.Coinbase {
		return fmt.Errorf("coinbase: want: %x have: %x", h.Coinbase, h2.Coinbase)
	}
	if h.MixHash != h2.MixDigest {
		return fmt.Errorf("MixHash: want: %x have: %x", h.MixHash, h2.MixDigest)
	}
	if h.Nonce != h2.Nonce {
		return fmt.Errorf("nonce: want: %x have: %x", h.Nonce, h2.Nonce)
	}
	if h.Number.Cmp(h2.Number) != 0 {
		return fmt.Errorf("number: want: %v have: %v", h.Number, h2.Number)
	}
	if h.ParentHash != h2.ParentHash {
		return fmt.Errorf("parent hash: want: %x have: %x", h.ParentHash, h2.ParentHash)
	}
	if h.ReceiptTrie != h2.ReceiptHash {
		return fmt.Errorf("receipt hash: want: %x have: %x", h.ReceiptTrie, h2.ReceiptHash)
	}
	if h.TransactionsTrie != h2.TxHash {
		return fmt.Errorf("tx hash: want: %x have: %x", h.TransactionsTrie, h2.TxHash)
	}
	if h.StateRoot != h2.Root {
		return fmt.Errorf("state hash: want: %x have: %x", h.StateRoot, h2.Root)
	}
	if h.UncleHash != h2.UncleHash {
		return fmt.Errorf("uncle hash: want: %x have: %x", h.UncleHash, h2.UncleHash)
	}
	if !bytes.Equal(h.ExtraData, h2.Extra) {
		return fmt.Errorf("extra data: want: %x have: %x", h.ExtraData, h2.Extra)
	}
	if h.Difficulty.Cmp(h2.Difficulty) != 0 {
		return fmt.Errorf("difficulty: want: %v have: %v", h.Difficulty, h2.Difficulty)
	}
	if h.GasLimit != h2.GasLimit {
		return fmt.Errorf("gasLimit: want: %d have: %d", h.GasLimit, h2.GasLimit)
	}
	if h.GasUsed != h2.GasUsed {
		return fmt.Errorf("gasUsed: want: %d have: %d", h.GasUsed, h2.GasUsed)
	}
	if h.Timestamp != h2.Time {
		return fmt.Errorf("timestamp: want: %v have: %v", h.Timestamp, h2.Time)
	}
	if (h.BaseFeePerGas == nil) != (h2.BaseFee == nil) || h.BaseFeePerGas != nil && h.BaseFeePerGas.Cmp(h2.BaseFee) != 0 {
		return fmt.Errorf("baseFeePerGas: want: %v have: %v", h.BaseFeePerGas, h2.BaseFee)
	}
	if h.Hash != h2.Hash() {
		return fmt.Errorf("hash: want: %x have: %x", h.Hash, h2.Hash())
	}
	return nil
}

func (t *BlockTest) validatePostState(statedb *state.StateDB) error {
	// validate post state accounts in test file against what we have in state db
	for addr, acct := range t.json.Post {
		// address is indirectly verified by the other fields, as it's the db key
		code2 := statedb.GetCode(addr)
		balance2 := statedb.GetBalance(addr)
		nonce2 := statedb.GetNonce(addr)
		if !bytes.Equal(code2, acct.Code) {
			return fmt.Errorf("account code mismatch for addr: %s want: %v have: %s", addr, acct.Code, hex.EncodeToString(code2))
		}
		if balance2.Cmp(acct.Balance) != 0 {
			return fmt.Errorf("account balance mismatch for addr: %s, want: %d, have: %d", addr, acct.Balance, balance2)
		}
		if nonce2 != acct.Nonce {
			return fmt.Errorf("account nonce mismatch for addr: %s want: %d have: %d", addr, acct.Nonce, nonce2)
		}
	}
	return nil
}

func (t *BlockTest) validateImportedHeaders(cm *core.BlockChain, validBlocks []btBlock) error {
	// to get constant lookup when verifying block headers by hash (some tests have many blocks)
	bmap := make(map[common.Hash]btBlock, len(t.json.Blocks))
	for _, b := range validBlocks {
		bmap[b.BlockHeader.Hash] = b
	}
	// iterate over blocks backwards from HEAD and validate imported
	// headers vs test file. some tests have reorgs, and we import
	// block-by-block, so we can only validate imported headers after
	// all blocks have been processed by BlockChain, as they may not
	// be part of the longest chain until last block is imported.
	for b := cm.CurrentBlock(); b.NumberU64() != 0; b = cm.GetBlockByHash(b.Header().ParentHash) {
		if err := validateHeader(bmap[b.Hash()].BlockHeader, b.Header()); err != nil {
			return fmt.Errorf("imported block header validation failed: %v", err)
		}
	}
	return nil
}
