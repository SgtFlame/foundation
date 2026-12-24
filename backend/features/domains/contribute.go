package domains

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

//go:embed domains-check.json
var checkGraph []byte

// Contribute registers the domain.* tools and calls, the Check domain node
// and the job's graph.
func Contribute(reg *extensions.Registry, deps func() Deps) error {
	ContributeAccess(reg)
	var g cognition.Graph
	if err := json.Unmarshal(checkGraph, &g); err != nil {
		return err
	}
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: g.ID, Order: 770, Source: source}, Graph: g, Editable: true})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: "domains.check", Order: 1100, Source: source}, Title: "Check domain", Category: "Infrastructure",
		Description: "Looks after one domain, in a job of the Infrastructure tenant: makes its zone when there is none, brings the records Axiom keeps in step (leaving those made by hand), looks which name servers the world sees, writes what it found on the infraDomain record and asks for the next check. What the DNS provider refuses becomes the domain's state problem, not a failed run.",
		Example:     "Check domain after On call, with the domain's record id",
		Tags:        []string{"infrastructure", "domain", "dns"},
		Kinds:       []string{livenodes.KindAction}, External: true, Effects: true,
		Sample: cognition.Values{"state": Live, "attention": 0.0},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""), cognition.DataPin("domain", "Domain", "string", "The infraDomain record's id, such as example_com")},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Then"),
				cognition.DataPin("state", "State", "string", "new, waiting, live or problem; empty when Axiom no longer looks after it"),
				cognition.DataPin("attention", "Attention", "number", "How many needed records wait for a person")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			id, _ := cognition.Get[string](in, "domain")
			dom, err := Check(x.ServiceArgs, deps(), id)
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"state": dom.State, "attention": float64(dom.Attention)}, cognition.Then, nil
		},
	})
	for i, t := range toolsOf(deps) {
		t.Order, t.Source = 720+i, source
		infra.RegisterToolAndCall(reg, t)
	}
	return nil
}

const (
	domainArg = `"domain":{"type":"string","description":"The domain, such as example.com"}`
	nameArg   = `"name":{"type":"string","description":"The record's name in the domain, such as www; @ for the domain itself"}`
	typeArg   = `"type":{"type":"string","enum":["A","AAAA","CNAME","MX","TXT","SRV","CAA","NS"],"description":"The record's type"}`
	seenArg   = `"seen":{"type":"array","items":{"type":"string"},"description":"The values the person was shown of the one made by hand; refused when it is no longer that"}`
)

func object(props, required string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":[` + required + `]}`)
}

type toolArgs struct {
	Domain     string   `json:"domain"`
	Connection string   `json:"connection"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	TTL        int      `json:"ttl"`
	Values     []string `json:"values"`
	Take       bool     `json:"take"`
	Seen       []string `json:"seen"`
}

func toolsOf(deps func() Deps) []tools.Tool {
	tool := func(id, title, description string, effect tools.Effect, input json.RawMessage, summary string, run func(Deps, tools.Call, toolArgs) (Domain, error)) tools.Tool {
		return tools.Tool{Descriptor: extensions.Descriptor{ID: "domain." + id}, Title: title, Description: description, Input: input, Effect: effect, Timeout: time.Minute,
			Run: func(call tools.Call) (tools.Result, error) {
				a, err := tools.Decode[toolArgs](call)
				if err != nil {
					return tools.Result{}, err
				}
				if err := May(call.ServiceArgs); err != nil {
					return tools.Result{}, err
				}
				dom, err := run(deps(), call, a)
				if err != nil {
					return tools.Result{}, err
				}
				content := map[string]any{}
				if dom.Name != "" {
					content["domain"] = shown(dom)
				}
				return tools.Result{Content: content, Summary: summary + " " + a.Domain}, nil
			}}
	}
	return []tools.Tool{
		tool("show", "Look at a domain", "A domain Axiom looks after: its state (waiting for the registrar's name servers, live, problem), the name servers to set and those seen, each record it needs and whether it is right, and the zone's other records.",
			tools.EffectRead, object(domainArg, `"domain"`), "Looked at", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return Get(c.ServiceArgs, d, a.Domain)
			}),
		tool("add", "Add a domain", "Has Axiom look after a domain's DNS from now on: its zone is made at the DNS provider (one already there is used as it is, its records kept), and the name servers to set where the domain was bought come with the first check, a few seconds later. Adding one twice changes nothing.",
			tools.EffectWrite, object(domainArg+`,"connection":{"type":"string","description":"The DNS connection of the Infrastructure tenant to keep it through; the only one when left out"}`, `"domain"`), "Added", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return Add(c.ServiceArgs, d, a.Domain, a.Connection)
			}),
		tool("setRecord", "Keep a record", "Has Axiom keep a DNS record of a domain, in place of the one asked for before under that name and type. A record made by hand that stands in its way is left, and the domain shows both, unless take says to replace it.",
			tools.EffectWrite, object(domainArg+","+nameArg+","+typeArg+`,"values":{"type":"array","items":{"type":"string"},"minItems":1,"description":"Its values as a zone file has them, without quotes: an address, \"10 mail.example.com\" for MX, a text for TXT"},"ttl":{"type":"integer","description":"How many seconds the world may remember it (3600)"},"take":{"type":"boolean","description":"Replace one made by hand"},`+seenArg, `"domain","name","type","values"`), "Set a record of", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return SetRecord(c.ServiceArgs, d, a.Domain, Need{Name: a.Name, Type: a.Type, TTL: a.TTL, Values: a.Values, Take: a.Take}, a.Seen)
			}),
		tool("removeRecord", "Remove a record", "Removes a DNS record a person had Axiom keep. One a feature needs, such as mail, is refused; one made by hand is removed only with take.",
			tools.EffectWrite, object(domainArg+","+nameArg+","+typeArg+`,"take":{"type":"boolean","description":"Remove it though it was made by hand"},`+seenArg, `"domain","name","type"`), "Removed a record of", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return RemoveRecord(c.ServiceArgs, d, a.Domain, a.Name, a.Type, a.Take, a.Seen)
			}),
		tool("takeOver", "Replace a record made by hand", "Puts a needed record in place of the one made by hand that blocks it, once.",
			tools.EffectWrite, object(domainArg+","+nameArg+","+typeArg+","+seenArg, `"domain","name","type"`), "Replaced a record of", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return TakeOver(c.ServiceArgs, d, a.Domain, a.Name, a.Type, a.Seen)
			}),
		tool("check", "Check a domain now", "Asks for a domain's check now rather than at its time: its records are brought in step and its name servers looked up, in a few seconds.",
			tools.EffectWrite, object(domainArg, `"domain"`), "Checking", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return CheckSoon(c.ServiceArgs, d, a.Domain)
			}),
		tool("remove", "Stop looking after a domain", "Has Axiom look after a domain no more. Its zone and every record stay at the DNS provider, so nothing that uses the domain breaks. Refused while a feature such as mail needs it.",
			tools.EffectWrite, object(domainArg, `"domain"`), "Stopped looking after", func(d Deps, c tools.Call, a toolArgs) (Domain, error) {
				return Domain{}, Remove(c.ServiceArgs, d, a.Domain)
			}),
	}
}

// shown is a domain as a tool gives it.
func shown(d Domain) map[string]any {
	return map[string]any{"name": d.Name, "id": d.ID, "state": d.State, "note": d.Note, "nameServers": d.NameServers, "seenServers": d.SeenServers,
		"records": d.Records, "others": d.Others, "needs": d.Wants, "attention": d.Attention, "checkedAt": d.CheckedAt, "nextAt": d.NextAt}
}

// Start asks for overdue checks now and every hour, until ctx ends.
func Start(ctx context.Context, deps func() Deps) {
	go func() {
		t := time.NewTicker(whileWrong)
		defer t.Stop()
		for {
			if err := Sweep(ctx, deps()); err != nil && ctx.Err() == nil {
				log.Error(ctx, err, "overdue domain checks were not asked for")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
