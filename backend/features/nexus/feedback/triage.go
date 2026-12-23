package feedback

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// The triage agent (forge 68n-3): one per space, turned on by its owner. It
// is a nexusAgent in the space's tenant that is in no channel and holds no
// role: the nexus-triageRun job hands it a topic, the space's feedback
// board and the posts that look alike, and keeps what it proposes as a
// nexusTriage record. A person accepts it by making or linking the task
// here, or dismisses it.

// Triage is a space's triage agent as the panel shows it.
type Triage struct {
	On           bool     `json:"on"`
	Tags         []string `json:"tags"`
	Instructions string   `json:"instructions"`
	// MayChange tells whether the caller may turn it on and off
	MayChange bool `json:"mayChange"`
}

// Duplicate is an earlier report the agent says a post looks like.
type Duplicate struct {
	Where   string `json:"where"` // task or topic
	ID      string `json:"id"`
	Tenant  string `json:"tenant,omitempty"`
	Channel string `json:"channel,omitempty"`
	Title   string `json:"title"`
	Ref     string `json:"ref"`
	Status  string `json:"status"`
	// Via is the earlier post a task was found through
	Via  string `json:"via"`
	Same bool   `json:"same"` // false for one only related
	Why  string `json:"why"`
	// Mine is false for a task in another member's tenant
	Mine bool `json:"mine"`
}

// Proposal is what the agent proposes for a post.
type Proposal struct {
	State      string      `json:"state"` // checking, proposed, accepted or dismissed
	Title      string      `json:"title"`
	Kind       string      `json:"kind"`
	Priority   string      `json:"priority"`
	Summary    string      `json:"summary"`
	Duplicates []Duplicate `json:"duplicates"`

	run string
}

// checkWait is how long Check waits for the agent before it says that the
// check goes on.
const checkWait = 60 * time.Second

func (d Deps) agentOf(post Post) data.Record {
	for _, r := range d.find(as(post.in, features.ServicePrincipal(post.Tenant)), nexus.EntityAgent, map[string]any{"triageSpace": post.Space}) {
		return r
	}
	return nil
}

// agentID is the id of a space's triage agent, a number as every agent's
// is, made from the space so two presses make one agent.
func agentID(space string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte("nexus-triage/" + space))
	return id(h.Sum64()>>1 | 1<<40)
}

func (d Deps) triage(post Post) Triage {
	t := Triage{Tags: []string{"bug", "idea"}, MayChange: authz.May(post.in.Context(), post.in.Principal, "space.manageRoles", post.Space)}
	if r := d.agentOf(post); r != nil {
		t.On = flag(r["enabled"])
		t.Instructions = str(r["instructions"])
		var tags []string
		if json.Unmarshal(r["triageTags"], &tags) == nil && len(tags) > 0 {
			t.Tags = tags
		}
	}
	return t
}

// proposal is the agent's proposal for a post, with its tasks as they
// stand now, or nil.
func (d Deps) proposal(args features.ServiceArgs, post Post) *Proposal {
	svc := as(post.in, features.ServicePrincipal(post.Tenant))
	r, _, err := data.Get(svc, d.Records, nexus.EntityTriage, post.ID)
	if err != nil || len(r) == 0 {
		return nil
	}
	p := &Proposal{State: str(r["state"]), Title: str(r["title"]), Kind: str(r["kind"]), Priority: str(r["priority"]), Summary: str(r["summary"]), Duplicates: []Duplicate{}, run: str(r["run"])}
	var found []Duplicate
	_ = json.Unmarshal(r["duplicates"], &found)
	for _, m := range found {
		if m.Where == "task" {
			m.Mine = m.Tenant == id(args.Principal.TenantID)
			if now, _, _ := data.Get(svc, d.Records, nexus.EntityFeedbackItem, post.Space+"-"+m.Tenant+"-"+m.ID); len(now) > 0 {
				m.Title, m.Ref, m.Status = str(now["title"]), str(now["ref"]), str(now["status"])
			}
		} else if d.read(post.in, nexus.EntityMessage, m.ID) == nil {
			continue // deleted since, or not theirs to read
		}
		p.Duplicates = append(p.Duplicates, m)
	}
	return p
}

// Check has the space's agent look at the post again and waits for what it
// proposes. A caller who stops waiting stops nothing: the proposal comes to
// the post when it is there.
func (d Deps) Check(args features.ServiceArgs, tenant, message string) (Proposal, *features.ServiceResponse) {
	post, fail := d.Post(args, tenant, message)
	if fail != nil {
		return Proposal{}, fail
	}
	if !d.triage(post).On {
		return Proposal{}, refuse(args, http.StatusConflict, "no_agent", "this space has no triage agent")
	}
	run := id(features.NewTSID())
	if fail := d.send(as(args, features.AppPrincipal(post.Tenant, nexus.AppID)), "nexus.triage.ask", post.ID, map[string]any{
		"channel": post.Channel, "space": post.Space, "run": run, "by": id(args.Principal.UserID)}); fail != nil {
		return Proposal{}, fail
	}
	wait, cancel := context.WithTimeout(args.Context(), checkWait)
	defer cancel()
	for {
		d.settle(args.Context(), post.Tenant)
		if p := d.proposal(args, post); p != nil && (p.run != run || p.State != "checking") {
			return *p, nil
		}
		select {
		case <-wait.Done():
			return Proposal{}, refuse(args, http.StatusGatewayTimeout, "still_checking", "the check takes longer than usual; its answer comes to the post when it is there")
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Dismiss takes the agent's proposal off the post.
func (d Deps) Dismiss(args features.ServiceArgs, tenant, message string) *features.ServiceResponse {
	post, fail := d.Post(args, tenant, message)
	if fail != nil {
		return fail
	}
	return d.settleProposal(args, post, "dismissed")
}

func (d Deps) settleProposal(args features.ServiceArgs, post Post, state string) *features.ServiceResponse {
	return d.send(as(args, features.AppPrincipal(post.Tenant, nexus.AppID)), "nexus.triage.settle", post.ID, map[string]any{"state": state, "by": id(args.Principal.UserID)})
}

// SetTriage turns the space's triage agent on or off, and says what it
// reads and should know. It costs model calls for each new topic, so only
// those who may manage the space's roles do.
func (d Deps) SetTriage(args features.ServiceArgs, tenant, message string, want Triage) (Triage, *features.ServiceResponse) {
	post, fail := d.Post(args, tenant, message)
	if fail != nil {
		return Triage{}, fail
	}
	if !d.triage(post).MayChange {
		return Triage{}, refuse(args, http.StatusForbidden, "access_denied", "only the space's owner turns its triage agent on or off")
	}
	tags := []string{}
	for _, t := range want.Tags {
		if t = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))); t != "" && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	if len(tags) > 20 || len(want.Instructions) > 4000 {
		return Triage{}, refuse(args, http.StatusBadRequest, "too_long", "name at most 20 tags, and keep the guidance under 4,000 characters")
	}
	agent := agentID(post.Space)
	if r := d.agentOf(post); r != nil {
		agent = str(r[data.MetaID])
	}
	if fail := d.send(as(args, features.AppPrincipal(post.Tenant, nexus.AppID)), "nexus.triage.setAgent", agent, map[string]any{
		"space": post.Space, "enabled": want.On, "tags": tags, "instructions": strings.TrimSpace(want.Instructions)}); fail != nil {
		return Triage{}, fail
	}
	d.settle(args.Context(), post.Tenant)
	return d.triage(post), nil
}

// others are the earlier posts accepted with this one, each one the caller
// may turn into work too and not a task of their tenant yet.
func (d Deps) others(args features.ServiceArgs, post Post, messages []string) ([]Post, *features.ServiceResponse) {
	if len(messages) > 3 {
		return nil, refuse(args, http.StatusBadRequest, "too_many", "link at most three posts at once")
	}
	var out []Post
	for _, m := range messages {
		if m == post.ID {
			continue
		}
		o, fail := d.Post(args, id(post.Tenant), m)
		if fail != nil {
			return nil, fail
		}
		if o.Space != post.Space {
			return nil, refuse(args, http.StatusBadRequest, "other_space", "a task made here links posts of this space")
		}
		if len(d.find(as(post.in, features.ServicePrincipal(post.Tenant)), nexus.EntityFeedback, map[string]any{"message": m, "itemTenant": id(args.Principal.TenantID)})) == 0 {
			out = append(out, o)
		}
	}
	return out, nil
}
