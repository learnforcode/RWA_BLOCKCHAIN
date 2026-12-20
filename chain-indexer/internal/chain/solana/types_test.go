package solana

import (
	"encoding/json"
	"testing"

	"github.com/mr-tron/base58"
)

func TestDecodeTxJSON(t *testing.T) {
	data := base58.Encode([]byte{1, 2, 3})
	raw := `{
		"slot": 11,
		"transaction": {
			"signatures": ["Sig111"],
			"message": {
				"accountKeys": ["Payer", "Prog"],
				"instructions": [{"programIdIndex": 1, "accounts": [0], "data": "` + data + `"}]
			}
		},
		"meta": {
			"err": null,
			"logMessages": ["Program Prog invoke [1]", "Program Prog success"],
			"innerInstructions": []
		}
	}`
	var env rawTxEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	tx, err := decodeTx(env, 11)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature != "Sig111" || !tx.Success {
		t.Fatalf("%+v", tx)
	}
	if len(tx.Instructions) != 1 || tx.Instructions[0].ProgramID != "Prog" {
		t.Fatalf("ix = %+v", tx.Instructions)
	}
	if string(tx.Instructions[0].Data) != string([]byte{1, 2, 3}) {
		t.Fatalf("data = %v", tx.Instructions[0].Data)
	}
}
