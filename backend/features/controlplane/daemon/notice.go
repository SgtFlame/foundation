package daemon

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
)

// Notify tells of a planned pause (forge 23d-7b) as the machine's daemon:
// an event on CTL, which a host's credentials already allow, so machines
// enrolled before it need no new ones.
func Notify(ctx context.Context, c Config, n maintenance.Notice) error {
	now := time.Now().UTC()
	n.ID = strconv.FormatInt(now.UnixNano(), 36)
	if err := n.Check(now); err != nil {
		return err
	}
	raw, _ := json.Marshal(n)
	return sayNotice(ctx, c, ctl.Event{Request: "notice-" + n.ID, Data: raw, At: now})
}

// ClearNotice tells that the pause is over, or called off.
func ClearNotice(ctx context.Context, c Config) error {
	now := time.Now().UTC()
	return sayNotice(ctx, c, ctl.Event{Request: "notice-" + strconv.FormatInt(now.UnixNano(), 36), At: now})
}

func sayNotice(ctx context.Context, c Config, e ctl.Event) error {
	t, ok := c.TargetOf()
	if !ok || t.Kind != ctl.KindHost {
		return log.Code("not_a_host").New("only a host's daemon tells of a pause")
	}
	d := &Daemon{Config: c}
	if err := d.Connect(nil); err != nil {
		return err
	}
	defer d.c.NC.Close()
	e.Kind, e.Target, e.Verb = ctl.EventNotice, t, "notice"
	return d.c.Report(ctx, e)
}
