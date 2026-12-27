package match

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"rwa/internal/apierr"
	"rwa/internal/model"
)

func TestValidatePairRejectsSelfTradeAndLimits(t *testing.T) {
	asset := uuid.New()
	account := uuid.New()
	buy := model.Order{ID: uuid.New(), AccountID: account, AssetID: asset, Side: model.SideBuy, Quantity: decimal.NewFromInt(5), Price: decimal.RequireFromString("25"), Status: model.OrderWorking}
	sell := model.Order{ID: uuid.New(), AccountID: account, AssetID: asset, Side: model.SideSell, Quantity: decimal.NewFromInt(5), Price: decimal.RequireFromString("25"), Status: model.OrderWorking}
	req := SubmitRequest{AssetID: asset, Quantity: decimal.NewFromInt(1), Price: decimal.RequireFromString("25")}
	err := validatePair(buy, sell, req)
	var ae *apierr.Error
	if err == nil || !asAPI(err, &ae) || ae.Code != apierr.SelfTrade {
		t.Fatalf("self trade: %v", err)
	}

	sell.AccountID = uuid.New()
	req.Price = decimal.RequireFromString("26")
	err = validatePair(buy, sell, req)
	if err == nil || !asAPI(err, &ae) || ae.Code != apierr.PriceOutsideLimit {
		t.Fatalf("price: %v", err)
	}
}

func asAPI(err error, dest **apierr.Error) bool {
	ae, ok := err.(*apierr.Error)
	if ok {
		*dest = ae
	}
	return ok
}

func TestValidateSubmitRequiresIDs(t *testing.T) {
	err := validateSubmit(SubmitRequest{})
	if err == nil {
		t.Fatal("expected invalid request")
	}
}
