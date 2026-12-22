package natsmon

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/nats-io/nats.go/jetstream"
)

// Bucket holds the collector's last answer in the control account, a key a
// tenant (t_<id>, t_0 for streams of no one tenant) and servers, gone a
// minute after the collector stops.
const (
	Bucket     = "mon_nats"
	TableTTL   = time.Minute
	keyServers = "servers"
	keyTenant  = "t_"
)

// Stream is a stream as people see it.
type Stream struct {
	Tenant     uint64     `json:"tenant,string"` // 0: no one tenant's
	TenantName string     `json:"tenantName,omitempty"`
	Account    string     `json:"account"`
	Name       string     `json:"name"` // NATS's own
	Kind       string     `json:"kind"`
	Title      string     `json:"title"`
	Server     string     `json:"server,omitempty"` // which leads it, in a cluster
	Messages   uint64     `json:"messages"`
	Bytes      uint64     `json:"bytes"`
	MaxBytes   int64      `json:"maxBytes,omitempty"`
	Last       uint64     `json:"last"` // the last sequence: how many ever came
	LastAt     time.Time  `json:"lastAt"`
	PerSecond  float64    `json:"perSecond"`
	Readers    int        `json:"readers"` // consumers without a name: open queries and watches
	Behind     bool       `json:"behind"`
	Consumers  []Consumer `json:"consumers"`
}

// Consumer is something that handles a stream's messages.
type Consumer struct {
	Name          string     `json:"name"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	About         string     `json:"about,omitempty"`
	Pending       uint64     `json:"pending"`    // not handed out yet
	AckPending    int        `json:"ackPending"` // handed out, not done
	Redelivered   int        `json:"redelivered"`
	Behind        bool       `json:"behind"`
	Since         *time.Time `json:"since,omitempty"` // since when something has been waiting
	OldestSeconds float64    `json:"oldestSeconds"`   // how long the oldest message has waited
}

// Server is a NATS server's figures.
type Server struct {
	Name          string    `json:"name"`
	Start         time.Time `json:"start"`
	Memory        int64     `json:"memory"`
	CPU           float64   `json:"cpu"` // per cent of one processor
	Connections   int       `json:"connections"`
	Subscriptions uint32    `json:"subscriptions"`
	In            int64     `json:"in"` // messages since it started
	Out           int64     `json:"out"`
	InBytes       int64     `json:"inBytes"`
	OutBytes      int64     `json:"outBytes"`
	InPerSecond   float64   `json:"inPerSecond"`
	OutPerSecond  float64   `json:"outPerSecond"`
	SlowConsumers int64     `json:"slowConsumers"`
	Stored        uint64    `json:"stored"` // bytes of its streams on disk
	StoreLimit    int64     `json:"storeLimit"`
	Requests      uint64    `json:"requests"` // to JetStream
	Errors        uint64    `json:"errors"`
}

type tenantTable struct {
	At      time.Time `json:"at"`
	Streams []Stream  `json:"streams"`
}

type serverTable struct {
	At        time.Time `json:"at"`
	Collector string    `json:"collector"` // the process that read them
	Servers   []Server  `json:"servers"`
}

func openTable(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	kv, err := js.CreateOrUpdateKeyValue(ctx, natsd.KV(jetstream.KeyValueConfig{Bucket: Bucket, Description: "What NATS last said of its streams, by tenant",
		History: 1, TTL: TableTTL, Storage: jetstream.MemoryStorage}))
	return kv, log.Wrapf(err, "make the bucket %s", Bucket)
}

func writeTable(ctx context.Context, kv jetstream.KeyValue, collector string, at time.Time, servers []Server, streams []Stream) error {
	raw, _ := json.Marshal(serverTable{At: at, Collector: collector, Servers: servers})
	if _, err := kv.Put(ctx, keyServers, raw); err != nil {
		return log.Wrap(err)
	}
	by := map[uint64][]Stream{}
	for _, s := range streams {
		by[s.Tenant] = append(by[s.Tenant], s)
	}
	for t, of := range by {
		raw, _ := json.Marshal(tenantTable{At: at, Streams: of})
		if _, err := kv.Put(ctx, keyTenant+strconv.FormatUint(t, 10), raw); err != nil {
			return log.Wrap(err)
		}
	}
	return nil
}
