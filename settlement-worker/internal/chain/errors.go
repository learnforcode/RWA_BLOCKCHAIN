package chain

import (
	"errors"
	"fmt"
)

// Kind classifies a chain or RPC failure.
type Kind int

const (
	KindTransport Kind = iota
	KindTimeout
	KindBusiness
	KindAlreadySettled
	KindUnknownProgram
	KindNonceMismatch
)

// Error is a classified chain failure.
type Error struct {
	Kind Kind
	Code string
	Err  error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return e.Code
	}
	if e.Code == "" {
		return e.Err.Error()
	}
	return e.Code + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func Transport(err error) *Error {
	return &Error{Kind: KindTransport, Code: "RPC_TRANSPORT", Err: err}
}

func Timeout(err error) *Error {
	return &Error{Kind: KindTimeout, Code: "RPC_TIMEOUT", Err: err}
}

func Business(code string, err error) *Error {
	return &Error{Kind: KindBusiness, Code: code, Err: err}
}

func AlreadySettled(err error) *Error {
	return &Error{Kind: KindAlreadySettled, Code: "ALREADY_SETTLED", Err: err}
}

func UnknownProgram(err error) *Error {
	return &Error{Kind: KindUnknownProgram, Code: "UNKNOWN_PROGRAM_ERROR", Err: err}
}

func NonceMismatch(err error) *Error {
	return &Error{Kind: KindNonceMismatch, Code: "NONCE_MISMATCH", Err: err}
}

// Classify extracts a chain.Error, or wraps err as transport.
func Classify(err error) *Error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce
	}
	return Transport(err)
}

func (k Kind) String() string {
	switch k {
	case KindTransport:
		return "transport"
	case KindTimeout:
		return "timeout"
	case KindBusiness:
		return "business"
	case KindAlreadySettled:
		return "already_settled"
	case KindUnknownProgram:
		return "unknown_program"
	case KindNonceMismatch:
		return "nonce_mismatch"
	default:
		return fmt.Sprintf("kind(%d)", int(k))
	}
}
