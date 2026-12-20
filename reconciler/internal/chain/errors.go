package chain

import (
	"errors"
	"fmt"
)

type Kind int

const (
	KindTransport Kind = iota
	KindTimeout
)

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
	default:
		return fmt.Sprintf("kind(%d)", int(k))
	}
}
