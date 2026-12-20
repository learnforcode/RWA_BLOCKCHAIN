package solana

import (
	"encoding/hex"
	"testing"

	"github.com/google/uuid"
	"github.com/mr-tron/base58"
)

// Golden bytes come from solana-sdk Message::new_with_blockhash and bincode::serialize.
const rustFixtureBincode = "01000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000100050a07070707070707070707070707070707070707070707070707070707070707070404040404040404040404040404040404040404040404040404040404040404050505050505050505050505050505050505050505050505050505050505050509090909090909090909090909090909090909090909090909090909090909090b4ef13799201966d087b96b2e6a4e1eaed97b29e5d100cb43419c08857b18070000000000000000000000000000000000000000000000000000000000000000030303030303030303030303030303030303030303030303030303030303030306a7d517192c568ee08a845f73d29788cf035c3145b21ab344d8062ea940000006ddf6e1d765a193d9cbe146ceeb79ac1cb485ed5f5b37913a8cf5857eff00a94d38b6c54280973e1d3aee4449755a9fd1e855b673e20246f2ab9e52f64528860808080808080808080808080808080808080808080808080808080808080808020503020700040400000009080000010306040805182c0e8a7b91d44f6abc317a5e0d9c4b1890d0030000000000"

func TestBincodeMatchesSignerFixture(t *testing.T) {
	tx := fixtureTx(t)
	got := hex.EncodeToString(encodeBincode(tx))
	if got != rustFixtureBincode {
		t.Fatalf("bincode mismatch\n got %s\nwant %s", got, rustFixtureBincode)
	}
	decoded, err := decodeBincode(encodeBincode(tx))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(encodeWire(decoded)) != rustFixtureBincode {
		t.Fatal("wire roundtrip changed bytes")
	}
}

func TestSettlementPDAMatchesRust(t *testing.T) {
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	pda, err := SettlementPDA(DefaultSettleProgramID, id)
	if err != nil {
		t.Fatal(err)
	}
	if pda != "m9JVbrt58Mz1op2qCwhAcKeBY5RyCsfZWLhFLqHqfo4" {
		t.Fatalf("pda = %s", pda)
	}
}

func fixtureTx(t *testing.T) versionedTx {
	t.Helper()
	payer := pubkeyOf(7)
	nonce := pubkeyOf(5)
	source := pubkeyOf(4)
	mint := pubkeyOf(3)
	dest := pubkeyOf(9)
	id := uuid.MustParse("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18")
	pda, err := SettlementPDA(DefaultSettleProgramID, id)
	if err != nil {
		t.Fatal(err)
	}
	ixs := []instruction{
		advanceNonceIx(nonce, payer),
		settleIx(DefaultSettleProgramID, payer, payer, source, dest, mint, pda, TokenProgramID, id, 250_000),
	}
	msg, err := compileLegacy(payer, ixs, pubkeyOf(8))
	if err != nil {
		t.Fatal(err)
	}
	return versionedTx{Signatures: unsignedSignatures(int(msg.NumRequiredSignatures)), Message: msg}
}

func pubkeyOf(b byte) string {
	var raw [32]byte
	for i := range raw {
		raw[i] = b
	}
	return base58.Encode(raw[:])
}
