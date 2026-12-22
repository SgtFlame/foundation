// Package monitoring is a server's part in watching the deployment (forge
// iteration 72, documentation/Monitoring.md): it sends its own figures to
// the monitoring store, and one server at a time reads NATS's.
package monitoring

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/SgtFlame/foundation/backend/features/monitoring/natsmon"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Sender sends gzipped figures to a VictoriaMetrics, or to the deployment's
// own through its gate (logging.Target.Via). instance, when given, is put
// on each as the label of that name.
func Sender(t logging.Target, instance string) func(ctx context.Context, zipped []byte) (int, string, error) {
	c := &http.Client{Timeout: 30 * time.Second}
	if t.Via != nil {
		c.Transport = t.Via
	}
	to := t.URL + "/api/v1/import/prometheus"
	if instance != "" {
		to += "?" + url.Values{"extra_label": {"instance=" + instance}}.Encode()
	}
	return func(ctx context.Context, zipped []byte) (int, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(zipped))
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Content-Encoding", "gzip")
		if t.Username != "" {
			req.SetBasicAuth(t.Username, t.Password)
		}
		resp, err := c.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		return resp.StatusCode, string(text), nil
	}
}

// Push sends what this process counts until ctx ends, as instance (the
// machine's name when empty, which a restart keeps, so a figure stays one
// line on a graph). A target without an address stores nothing.
func Push(ctx context.Context, t logging.Target, instance string) {
	if t.URL == "" {
		return
	}
	if instance == "" {
		instance, _ = os.Hostname()
	}
	go (&metrics.Pusher{Send: Sender(t, instance), Collect: Collect}).Run(ctx)
}

// WatchNATS reads NATS's own figures until ctx ends: as the system account
// where a deployment has one, else from the server embedded in this
// process. An external server without accounts tells nobody, and is not
// watched.
func WatchNATS(ctx context.Context, ns *natsd.Server, system *nats.Conn, control jetstream.JetStream, process string, t logging.Target) {
	d := natsmon.Deps{Control: control, Process: process, System: system, Services: ns.Conn()}
	switch {
	case system != nil:
		d.Source = natsmon.System{Conn: system}
	case ns.Embedded() != nil:
		d.Source = natsmon.Embedded{Server: ns.Embedded()}
	default:
		return
	}
	if t.URL != "" {
		d.Send = Sender(t, "")
	}
	natsmon.Start(ctx, d)
}
