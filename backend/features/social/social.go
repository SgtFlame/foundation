// Package social is the contract for social networks a business publishes
// to (forge 62h-2a): social.publishing@1, which Bluesky, Mastodon and the
// Social test server implement, so the go-to-market app's scheduled posts
// publish the same way to every network. The test server is
// social/socialtest and the suite every type passes is social/contracttest.
package social

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The contract's reference.
const (
	ContractID  = "social.publishing"
	ContractRef = "social.publishing@1"
)

// MaxMetricsIDs is how many posts one post.metrics call may ask about.
const MaxMetricsIDs = 100

// Account is the connection's account (account.check).
type Account struct {
	Network   string `json:"network"`
	Handle    string `json:"handle"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url,omitempty"`
	MaxLength int    `json:"maxLength"`
	MaxImages int    `json:"maxImages"`
}

// Image is an image to attach to a post, its content base64 encoded.
type Image struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Data        string `json:"data"`
	Alt         string `json:"alt,omitempty"`
}

// PostedImage is an image of a published post.
type PostedImage struct {
	URL string `json:"url,omitempty"`
	Alt string `json:"alt,omitempty"`
}

// Post is a published post.
type Post struct {
	ID     string        `json:"id"`
	URL    string        `json:"url"`
	Key    string        `json:"key,omitempty"`
	Text   string        `json:"text"`
	Images []PostedImage `json:"images,omitempty"`
	Posted string        `json:"posted"`
}

// Metrics are a post's counts when they were read. A count the network
// does not give is left out (nil).
type Metrics struct {
	ID          string `json:"id"`
	Likes       *int   `json:"likes,omitempty"`
	Reposts     *int   `json:"reposts,omitempty"`
	Replies     *int   `json:"replies,omitempty"`
	Quotes      *int   `json:"quotes,omitempty"`
	Impressions *int   `json:"impressions,omitempty"`
	Clicks      *int   `json:"clicks,omitempty"`
	At          string `json:"at"`
}

// AccountSchema is the account shape's JSON Schema.
const AccountSchema = `{"type":"object","description":"The connection's account","properties":{
  "network":{"type":"string","description":"The network, e.g. bluesky, mastodon"},
  "handle":{"type":"string","description":"The account's handle, e.g. axiom.bsky.social or @axiom@mastodon.social"},
  "name":{"type":"string","description":"Its display name"},
  "url":{"type":"string","description":"Its profile's address"},
  "maxLength":{"type":"integer","description":"The longest post text the network takes, in characters"},
  "maxImages":{"type":"integer","description":"How many images a post may carry"}},"required":["network","handle","maxLength","maxImages"]}`

// PostSchema is the published post's JSON Schema.
const PostSchema = `{"type":"object","description":"A published post","properties":{
  "id":{"type":"string","description":"The post's id at the network"},
  "url":{"type":"string","description":"Where anyone reads it"},
  "key":{"type":"string","description":"The key it was published with"},
  "text":{"type":"string","description":"Its text"},
  "images":{"type":"array","description":"Its images","items":{"type":"object","properties":{"url":{"type":"string","description":"Where the network serves it"},"alt":{"type":"string","description":"Its description"}}}},
  "posted":{"type":"string","description":"When it was published, RFC 3339"}},"required":["id","url","text","posted"]}`

// MetricsSchema is one post's metrics' JSON Schema.
const MetricsSchema = `{"type":"object","description":"A post's counts when they were read; a count the network does not give is left out","properties":{
  "id":{"type":"string","description":"The post's id"},
  "likes":{"type":"integer","description":"Likes (favourites)"},
  "reposts":{"type":"integer","description":"Reposts (boosts)"},
  "replies":{"type":"integer","description":"Replies"},
  "quotes":{"type":"integer","description":"Quote posts"},
  "impressions":{"type":"integer","description":"How many times it was shown, where the network tells"},
  "clicks":{"type":"integer","description":"Link clicks, where the network tells"},
  "at":{"type":"string","description":"When they were read, RFC 3339"}},"required":["id","at"]}`

const imageSchema = `{"type":"object","description":"An image to attach","properties":{
  "name":{"type":"string","description":"Its file name"},
  "contentType":{"type":"string","description":"Its media type: image/png, image/jpeg, image/gif or image/webp"},
  "data":{"type":"string","description":"Its content, base64 encoded"},
  "alt":{"type":"string","description":"Its description for people who cannot see it"}},"required":["name","contentType","data"]}`

// PostExample is an example post.
const PostExample = `{"id":"p-1","url":"https://bsky.app/profile/axiom.bsky.social/post/p-1","key":"gtm-42","text":"Axiom is live.","posted":"2026-12-10T15:00:00Z"}`

func obj(props string, required ...string) json.RawMessage {
	r := ""
	if len(required) > 0 {
		b, _ := json.Marshal(required)
		r = `,"required":` + string(b)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `}` + r + `}`)
}

// Contract is social.publishing@1.
func Contract() connectors.Contract {
	retryable := []string{connectors.CodeRateLimited, connectors.CodeUnavailable}
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "Social publishing", Description: "Publishes to a social network as the connection's account (Bluesky, Mastodon): the account's handle and limits, publishing a post with images (keyed, so a retry publishes once), deleting one, and reading back posts' likes, reposts, replies and, where the network tells, impressions and clicks. Every network implements it, so a scheduled post publishes the same way everywhere.", Tags: []string{"social", "publishing", "marketing", "posts"}},
		Operations: []connectors.Operation{
			{
				ID: "account.check", Title: "Check the account", Description: "Signs in and gives the account: its network, handle, name, profile address, and the longest text and most images a post may have.",
				Effect: connectors.EffectRead, Args: obj(``), Result: json.RawMessage(AccountSchema),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"network":"bluesky","handle":"axiom.bsky.social","name":"Axiom","url":"https://bsky.app/profile/axiom.bsky.social","maxLength":300,"maxImages":4}`)}},
				Errors:   append([]string{connectors.CodeAuth}, retryable...),
			},
			{
				ID: "post.create", Title: "Publish a post", Description: "Publishes a post as the connection's account, with up to the account's maxImages images, under our key: a key already used publishes nothing and gives that post. A text longer than maxLength, too many images or an image the network refuses is invalid.",
				Effect: connectors.EffectSend, Key: "key",
				Args: obj(`"key":{"type":"string","description":"Our id for the post, the idempotency key"},
  "text":{"type":"string","description":"The post's text; links and hashtags as written"},
  "images":{"type":"array","items":`+imageSchema+`,"description":"Images to attach, in order"}`, "key", "text"),
				Result:   json.RawMessage(PostSchema),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"key":"gtm-42","text":"Axiom is live."}`), Result: json.RawMessage(PostExample)}},
				Errors:   append([]string{connectors.CodeInvalid, connectors.CodeAuth}, retryable...),
			},
			{
				ID: "post.delete", Title: "Delete a post", Description: "Deletes a post the connection's account published. Deleting one that is gone succeeds, with deleted false.",
				Effect: connectors.EffectSend, Destructive: true,
				Args:     obj(`"id":{"type":"string","description":"The post's id"}`, "id"),
				Result:   obj(`"deleted":{"type":"boolean","description":"Whether there was a post to delete"}`, "deleted"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"id":"p-1"}`), Result: json.RawMessage(`{"deleted":true}`)}},
				Errors:   append([]string{connectors.CodeInvalid, connectors.CodeAuth}, retryable...),
			},
			{
				ID: "post.metrics", Title: "Read posts' metrics", Description: "The current likes, reposts, replies and quotes of up to 100 posts, and impressions and clicks where the network tells; posts that are gone are listed in missing.",
				Effect: connectors.EffectRead,
				Args:   obj(`"ids":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":100,"description":"The posts' ids"}`, "ids"),
				Result: obj(`"metrics":{"type":"array","items":`+MetricsSchema+`,"description":"Each post's counts"},
  "missing":{"type":"array","items":{"type":"string"},"description":"Ids of posts that are gone"}`, "metrics"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"ids":["p-1"]}`), Result: json.RawMessage(`{"metrics":[{"id":"p-1","likes":12,"reposts":3,"replies":2,"at":"2026-12-11T09:00:00Z"}]}`)}},
				Errors:   append([]string{connectors.CodeInvalid, connectors.CodeAuth}, retryable...),
			},
			{
				ID: "check", Title: "Check", Description: "Signs in: whether the connection's credentials work.",
				Effect: connectors.EffectRead, Args: obj(``),
				Result:   obj(`"ok":{"type":"boolean","description":"Always true: a failure is an error"}`, "ok"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors:   []string{connectors.CodeAuth, connectors.CodeUnavailable},
			},
		},
	}
}

// Contribute registers social.publishing@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, "social", []connectors.Contract{Contract()}, nil)
}
