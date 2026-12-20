package settlement

import "github.com/mr-tron/base58"

func encodeKey(raw []byte) string {
	return base58.Encode(raw)
}
