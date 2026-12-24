package conversationhandlers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
)

type feed struct {
	args    features.ServiceArgs
	ready   chan struct{}
	changes chan live.Delta
}

func (f *feed) Args() features.ServiceArgs               { return f.args }
func (f *feed) Context() context.Context                 { return f.args.Context() }
func (f *feed) Params() json.RawMessage                  { return nil }
func (f *feed) Store() live.Store                        { return nil }
func (f *feed) Snapshot(any, live.Position)              { close(f.ready) }
func (f *feed) Change(delta live.Delta, _ live.Position) { f.changes <- delta }

// forge 15m: a person hears of their own conversations alone.
func TestChangesAreTheOwners(t *testing.T) {
	reg := extensions.NewRegistry()
	changes := conversation.NewChanges()
	ContributeChanges(reg, changes)
	ctx, cancel := context.WithCancel(context.Background())
	p := features.LocalPrincipal()
	f := &feed{args: features.ServiceArgs{Ctx: ctx, Principal: p}, ready: make(chan struct{}), changes: make(chan live.Delta, 4)}
	ended := make(chan error, 1)
	go func() { ended <- live.Queries.All(reg)[0].Run(f) }()
	<-f.ready
	changes.Publish(conversation.Changed{TenantID: p.TenantID, OwnerID: p.UserID + 1, ConversationID: 5})
	changes.Publish(conversation.Changed{TenantID: p.TenantID + 1, OwnerID: p.UserID, ConversationID: 6})
	changes.Publish(conversation.Changed{TenantID: p.TenantID, OwnerID: p.UserID, ConversationID: 7})
	select {
	case d := <-f.changes:
		if d.Op != "upsert" || d.Key != "7" {
			t.Errorf("told %+v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("told nothing")
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
