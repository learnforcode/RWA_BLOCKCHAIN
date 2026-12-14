package money

import (
	"errors"
	"math/big"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidPrecision = errors.New("invalid precision")
	ErrAmountOverflow   = errors.New("amount overflow")
)

// FractionDigits is the number of digits after the decimal point,
// ignoring trailing zeros.
func FractionDigits(d decimal.Decimal) int32 {
	coeff := new(big.Int).Abs(d.Coefficient())
	exp := d.Exponent()
	if coeff.Sign() == 0 {
		return 0
	}
	ten := big.NewInt(10)
	mod := new(big.Int)
	for {
		mod.Mod(coeff, ten)
		if mod.Sign() != 0 {
			break
		}
		coeff.Quo(coeff, ten)
		exp++
	}
	if exp >= 0 {
		return 0
	}
	return -exp
}

func integerDigits(d decimal.Decimal) int {
	intPart := d.Abs().Truncate(0)
	if intPart.IsZero() {
		return 0
	}
	return len(intPart.BigInt().String())
}

// FitsQuote reports whether d can be stored in NUMERIC(38, 18) without rounding.
func FitsQuote(d decimal.Decimal) error {
	if FractionDigits(d) > 18 || integerDigits(d) > 20 {
		return ErrInvalidPrecision
	}
	return nil
}

// AmountRaw converts a base-asset quantity into mint minor units.
// A non-integer result is rejected.
func AmountRaw(quantity decimal.Decimal, decimals int) (uint64, error) {
	if decimals < 0 || decimals > 18 {
		return 0, ErrInvalidPrecision
	}
	if err := FitsQuote(quantity); err != nil {
		return 0, err
	}
	raw := quantity.Mul(decimal.New(1, int32(decimals)))
	if !raw.Equal(raw.Truncate(0)) {
		return 0, ErrInvalidPrecision
	}
	bi := raw.BigInt()
	if bi.Sign() <= 0 || !bi.IsUint64() {
		return 0, ErrAmountOverflow
	}
	return bi.Uint64(), nil
}
