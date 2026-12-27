package apierr

const (
	InvalidRequest      = "INVALID_REQUEST"
	InvalidPrecision    = "INVALID_PRECISION"
	AmountOverflow      = "AMOUNT_OVERFLOW"
	IdempotentReplay    = "IDEMPOTENT_REPLAY"
	IdempotentMismatch  = "IDEMPOTENT_MISMATCH"
	AccountNotLinked    = "ACCOUNT_NOT_LINKED"
	AccountMismatch     = "ACCOUNT_MISMATCH"
	AssetNotFound       = "ASSET_NOT_FOUND"
	AssetNotTradable    = "ASSET_NOT_TRADABLE"
	AssetAccountInvalid = "ASSET_ACCOUNT_INVALID"
	OrderNotFound       = "ORDER_NOT_FOUND"
	OrderNotCancelable  = "ORDER_NOT_CANCELABLE"
	OrderNotOpen        = "ORDER_NOT_OPEN"
	QuantityExceeds     = "QUANTITY_EXCEEDS_REMAINING"
	PriceOutsideLimit   = "PRICE_OUTSIDE_LIMIT"
	SideMismatch        = "SIDE_MISMATCH"
	AssetMismatch       = "ASSET_MISMATCH"
	SelfTrade           = "SELF_TRADE"
	VersionConflict     = "VERSION_CONFLICT"
	SettlementNotFound  = "SETTLEMENT_NOT_FOUND"
	Unauthorized        = "UNAUTHORIZED"
	DBUnavailable       = "DB_UNAVAILABLE"
	InconsistentState   = "INCONSISTENT_STATE"
	Internal            = "INTERNAL"
)

// Error is a stable client-visible failure.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func Invalid(message string) *Error {
	return New(400, InvalidRequest, message)
}

func Precision(message string) *Error {
	return New(400, InvalidPrecision, message)
}

func Overflow() *Error {
	return New(400, AmountOverflow, "amount_raw exceeds uint64")
}

func NotFound(code, message string) *Error {
	return New(404, code, message)
}

func Conflict(code, message string) *Error {
	return New(409, code, message)
}

func Unavailable(message string) *Error {
	return New(503, DBUnavailable, message)
}
