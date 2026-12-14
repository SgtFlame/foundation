package notifications

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Unread is one unread notification, as a digest lists it (forge 68d-2).
type Unread struct {
	Title, Body, Link string
	At                time.Time
}

// UnreadSince lists args' user's unread notifications made at or after
// since, read as the user (a guest's mention digest, forge 68d-2).
func UnreadSince(args features.ServiceArgs, d Deps, since time.Time) ([]Unread, error) {
	user := userOf(args.Principal)
	if user == "" || d.Projections == nil {
		return nil, nil
	}
	where, _ := json.Marshal(user)
	res, err := data.Find(args, d, data.Query{Entity: Entity, Where: map[string]json.RawMessage{"recipient": where, "read": json.RawMessage("false")}})
	if err != nil {
		return nil, err
	}
	var out []Unread
	for _, r := range res.Records {
		var n struct {
			Title, Body, Link string
		}
		var at string
		_ = json.Unmarshal(r["title"], &n.Title)
		_ = json.Unmarshal(r["body"], &n.Body)
		_ = json.Unmarshal(r["link"], &n.Link)
		_ = json.Unmarshal(r[data.MetaCreatedAt], &at)
		when, err := time.Parse(time.RFC3339Nano, at)
		if err != nil || when.Before(since) {
			continue
		}
		out = append(out, Unread{Title: n.Title, Body: n.Body, Link: n.Link, At: when})
	}
	return out, nil
}
