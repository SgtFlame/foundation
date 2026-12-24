package hosttest_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/contracttest"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/hosttest"
)

func TestContractSuite(t *testing.T) {
	ctx := adapter.Context{Context: context.Background()}
	sess, err := hosttest.New().Impl().Open(ctx, adapter.Connection{ID: "c", Type: hosttest.TypeID})
	if err != nil {
		t.Fatal(err)
	}
	of := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract = contract
			return sess.Call(c, op, raw)
		}
	}
	call, control := of(mailhosting.ContractRef), of(hosttest.ControlRef)
	contracttest.Run(t, call, contracttest.Options{Domain: "example.test", Senders: func() []string {
		raw, err := control("show", map[string]string{"domain": "example.test"})
		var r struct{ Senders []string }
		if err != nil || json.Unmarshal(raw, &r) != nil {
			t.Fatal(string(raw), err)
		}
		return r.Senders
	}})
	_, _ = control("fail", map[string]any{"operation": "check", "kind": "auth"})
	if _, err := call("check", nil); contracttest.Code(err) != "auth" {
		t.Fatal(err)
	}
}
