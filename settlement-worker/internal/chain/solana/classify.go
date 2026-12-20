package solana

import (
	"encoding/json"
	"fmt"
	"strings"

	"settlement-worker/internal/chain"
)

func classifyChainErr(errVal any, logs []string) error {
	text := strings.ToLower(fmt.Sprint(errVal) + " " + strings.Join(logs, " "))
	switch {
	case strings.Contains(text, "alreadysettled") || strings.Contains(text, "already in use") || customCode(errVal) == 6000:
		return chain.AlreadySettled(fmt.Errorf("%v", errVal))
	case strings.Contains(text, "insufficient") || strings.Contains(text, "custom program error: 0x1"):
		return chain.Business("INSUFFICIENT_ONCHAIN_BALANCE", fmt.Errorf("%v", errVal))
	case strings.Contains(text, "mintmismatch") || customCode(errVal) == 6001:
		return chain.Business("MINT_MISMATCH", fmt.Errorf("%v", errVal))
	case strings.Contains(text, "owner") && strings.Contains(text, "mismatch"):
		return chain.Business("ACCOUNT_OWNER_MISMATCH", fmt.Errorf("%v", errVal))
	case strings.Contains(text, "blockhash not found") || strings.Contains(text, "nonce"):
		return chain.NonceMismatch(fmt.Errorf("%v", errVal))
	default:
		return chain.UnknownProgram(fmt.Errorf("%v", errVal))
	}
}

func customCode(errVal any) int {
	raw, err := json.Marshal(errVal)
	if err != nil {
		return -1
	}
	var wrap struct {
		InstructionError []any `json:"InstructionError"`
	}
	if json.Unmarshal(raw, &wrap) != nil || len(wrap.InstructionError) < 2 {
		return -1
	}
	switch v := wrap.InstructionError[1].(type) {
	case map[string]any:
		if n, ok := v["Custom"].(float64); ok {
			return int(n)
		}
	}
	return -1
}

func classifySendErr(err error) error {
	if err == nil {
		return nil
	}
	if ce := chain.Classify(err); ce.Kind == chain.KindTimeout || ce.Kind == chain.KindTransport {
		return ce
	}
	return classifyChainErr(err.Error(), nil)
}
