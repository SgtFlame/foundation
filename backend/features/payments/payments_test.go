package payments_test

import (
	"errors"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/payments"
)

func TestContract(t *testing.T) {
	if ps := connectors.CheckContract(payments.Contract()); len(ps) > 0 {
		t.Fatal(ps)
	}
	for _, e := range payments.Events {
		if payments.EventName(e.Type) != e.Name || payments.StripeType(e.Name) != e.Type {
			t.Fatal(e)
		}
	}
}

func TestCheckCheckout(t *testing.T) {
	ok := payments.CheckoutArgs{Key: "k", Mode: "payment", SuccessURL: "https://x.test/ok", Lines: []payments.Line{{Name: "Invoice", UnitAmount: 100, Currency: "usd"}}}
	if err := payments.CheckCheckout(ok); err != nil {
		t.Fatal(err)
	}
	bad := []payments.CheckoutArgs{
		{Mode: "payment", SuccessURL: "https://x.test", Lines: ok.Lines},
		{Key: "k", Mode: "gift", SuccessURL: "https://x.test", Lines: ok.Lines},
		{Key: "k", Mode: "payment", SuccessURL: "x.test", Lines: ok.Lines},
		{Key: "k", Mode: "payment", SuccessURL: "https://x.test"},
		{Key: "k", Mode: "payment", SuccessURL: "https://x.test", Lines: []payments.Line{{Name: "x", UnitAmount: 1, Currency: "USD"}}},
		{Key: "k", Mode: "subscription", SuccessURL: "https://x.test", Lines: ok.Lines},
		{Key: "k", Mode: "payment", SuccessURL: "https://x.test", Lines: []payments.Line{{Price: "price_1"}}, TrialDays: 7},
	}
	for i, a := range bad {
		if codeOf(payments.CheckCheckout(a)) != connectors.CodeInvalid {
			t.Fatalf("%d passed", i)
		}
	}
}

func codeOf(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}
