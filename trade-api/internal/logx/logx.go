package logx

import "context"

type fieldsKey struct{}

// Fields are the correlation ids for one request log line.
type Fields struct {
	OrderID       string
	ExecutionID   string
	ClientOrderID string
	SettlementID  string
	MatchID       string
}

// With attaches a mutable field bag to ctx. Call it once at the start of a request.
func With(ctx context.Context) context.Context {
	if _, ok := ctx.Value(fieldsKey{}).(*Fields); ok {
		return ctx
	}
	return context.WithValue(ctx, fieldsKey{}, &Fields{})
}

// Set updates the bag on ctx. Missing bags are ignored.
func Set(ctx context.Context, fn func(*Fields)) {
	f, _ := ctx.Value(fieldsKey{}).(*Fields)
	if f == nil || fn == nil {
		return
	}
	fn(f)
}

// From returns the bag, or an empty one.
func From(ctx context.Context) Fields {
	f, _ := ctx.Value(fieldsKey{}).(*Fields)
	if f == nil {
		return Fields{}
	}
	return *f
}
