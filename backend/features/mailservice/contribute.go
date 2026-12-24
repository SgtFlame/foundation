package mailservice

import (
	_ "embed"
	"encoding/json"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/tools"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
)

//go:embed mail-service-check.json
var checkGraph []byte

// SectionID is the deployment's settings.
const SectionID = "mail.service"

// Feature is what its usage is recorded under.
const Feature = "mail"

const schema = `{"type":"object","properties":{
  "hourly":{"type":"integer","title":"Messages an hour, all together","description":"What the sending service lets this Axiom send in an hour: 100 for a new Azure subscription, more once Microsoft raised it","min":1,"max":1000000},
  "perMinute":{"type":"integer","title":"Messages a minute, all together","description":"30 for a new Azure subscription","min":1,"max":100000},
  "reserve":{"type":"integer","title":"Kept for Axiom's own mail","description":"How many of the hour are kept for sign-in codes, invitations and alerts, whatever tenants send","min":0,"max":1000000},
  "mailboxes":{"type":"integer","title":"Mailboxes of a new domain","description":"How many mailboxes a tenant may make in a domain, unless said otherwise when it is turned on","min":0,"max":90},
  "storageMB":{"type":"integer","title":"Storage of each mailbox (MB)","min":0,"max":102400},
  "tenantHourly":{"type":"integer","title":"Messages an hour of a new domain","description":"How many messages a tenant may send from a domain in an hour, unless said otherwise","min":0,"max":100000}}}`

// Contribute registers the mail service: its access, settings, queries,
// the mailService.* and mailbox.* tools and calls, their nodes and the
// job's graph.
func Contribute(reg *extensions.Registry, deps func() Deps) error {
	ContributeAccess(reg)
	defaults, _ := json.Marshal(DefaultSettings)
	config.Sections.Register(reg, config.Section{
		Descriptor: extensions.Descriptor{ID: SectionID, Order: 122, Source: source}, Title: "Mail servers",
		Description: "How much Axiom's own mail servers send, all tenants together, and what a domain gets when mail is turned on for it (forge 23k-3).",
		Category:    []string{"System", "Mail"}, Scopes: []string{"app"}, Schema: json.RawMessage(schema), Defaults: defaults, Version: 1,
	})
	contributeQueries(reg, deps)
	var g cognition.Graph
	if err := json.Unmarshal(checkGraph, &g); err != nil {
		return err
	}
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: g.ID, Order: 771, Source: source}, Graph: g, Editable: true})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: "mailservice.check", Order: 1102, Source: source}, Title: "Prepare mail service", Category: "Infrastructure",
		Description: "Prepares one domain for mail on Axiom's servers, in a job of the Infrastructure tenant: adds it to the sending service, has the domain hold the records that prove it, has them checked, turns sending on, registers the mailboxes' addresses, writes how far it is on the infraMailService record and asks for the next check. What goes wrong becomes the service's state problem, not a failed run.",
		Example:     "Prepare mail service after On call, with the service's record id",
		Tags:        []string{"infrastructure", "mail", "domain"},
		Kinds:       []string{livenodes.KindAction}, External: true, Effects: true,
		Sample: cognition.Values{"state": Ready},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""), cognition.DataPin("service", "Service", "string", "The infraMailService record's id, such as example_com")},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Then"),
				cognition.DataPin("state", "State", "string", "new, preparing, ready, problem or off; empty when the service was removed")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			id, _ := cognition.Get[string](in, "service")
			s, err := Check(x.ServiceArgs, deps(), id)
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"state": s.State}, cognition.Then, nil
		},
	})
	services, boxes := serviceTools(deps), mailboxTools(deps)
	cognition.Nodes.Register(reg, changeNode("mailservice.change", "Change mail service", 1103, services, "mailService.",
		"Does with a domain's mail on Axiom's servers what a super administrator asks, as the run's person, who must be one: enable (let a tenant use a domain), change (its limits, sending on or off), check now, remove or show, as the mailService.* tools do.",
		"Change mail service from the domain page's Turn on button, with action enable and the tenant chosen",
		cognition.Values{"result": map[string]any{"domain": "example.com", "state": Preparing}, "message": ""}))
	cognition.Nodes.Register(reg, changeNode("mailservice.mailbox", "Change mailbox", 1104, boxes, "mailbox.",
		"Makes, changes or removes a mailbox on Axiom's servers, as the run's person, who must be a mail administrator of the tenant: create, change or remove, as the mailbox.* tools do. create gives the new mailbox, whose id a mail connection names.",
		"Change mailbox from the Mailboxes page's New button, with action create, the name and the domain",
		cognition.Values{"result": map[string]any{"id": "1", "address": "maya@example.com", "name": "Maya", "on": true}, "message": ""}))
	for i, t := range append(services, boxes...) {
		t.Order, t.Source = 730+i, source
		infra.RegisterToolAndCall(reg, t)
	}
	return nil
}

// changeNode does what a family of tools does, for a page's button: the
// person who pressed it is checked as the tools check them.
func changeNode(id, title string, order int, list []tools.Tool, prefix, description, example string, sample cognition.Values) cognition.NodeType {
	runs := map[string]tools.Tool{}
	ids := []string{}
	for _, t := range list {
		a := strings.TrimPrefix(t.ID, prefix)
		runs[a], ids = t, append(ids, a)
	}
	return cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: id, Order: order, Source: source}, Title: title, Category: "Infrastructure",
		Description: description + " Continues by Failed with why when it is refused.", Example: example,
		Tags:  []string{"mail", "domain"},
		Kinds: []string{uinodes.KindHandler, livenodes.KindAction}, External: true, Effects: true, Sample: sample,
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""),
				cognition.DataPin("action", "Action", "string", "What to do: one of "+strings.Join(ids, ", ")),
				cognition.DataPin("args", "Arguments", "json", "The arguments, as the tool "+prefix+"<action> takes them")},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Then"), cognition.ExecPin("failed", "Failed"),
				cognition.DataPin("result", "Result", "json", "What the tool gives; empty after remove"),
				cognition.DataPin("message", "Message", "string", "Why it was refused")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			action, _ := cognition.Get[string](in, "action")
			t, ok := runs[action]
			var err error = refuse("bad_action", "there is no action %q: it is one of %s", action, strings.Join(ids, ", "))
			var res tools.Result
			if ok {
				raw, _ := json.Marshal(in["args"])
				if err = tools.CheckArgs(t.Input, raw); err == nil {
					res, err = t.Run(tools.Call{ServiceArgs: x.ServiceArgs, ID: t.ID, Name: t.ID, Args: raw})
				}
			}
			if err != nil {
				return cognition.Values{"result": nil, "message": err.Error()}, "failed", nil
			}
			return cognition.Values{"result": res.Content["result"], "message": ""}, cognition.Then, nil
		},
	}
}

func object(props, required string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":[` + required + `]}`)
}

const (
	domainArg  = `"domain":{"type":"string","description":"The domain, such as example.com"}`
	addressArg = `"address":{"type":"string","description":"The mailbox's address, such as maya@example.com"}`
	limitArgs  = `"sending":{"type":"boolean","description":"Whether the tenant may send from it; false stops the very next message"},
  "mailboxes":{"type":"integer","description":"How many mailboxes the tenant may make in it"},
  "storageMB":{"type":"integer","description":"How much mail each may keep, in megabytes"},
  "hourlyLimit":{"type":"integer","description":"How many messages it may send in an hour"}`
	aliasArg = `"aliases":{"type":"array","items":{"type":"string"},"description":"Its other addresses, the parts before the @"}`
	titleArg = `"title":{"type":"string","description":"The name people see, such as Maya Chen or Support"}`
)

func tool[A any](deps func() Deps, id, title, description string, effect tools.Effect, input json.RawMessage, run func(Deps, tools.Call, A) (any, string, error)) tools.Tool {
	return tools.Tool{Descriptor: extensions.Descriptor{ID: id}, Title: title, Description: description, Input: input, Effect: effect, Timeout: time.Minute,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[A](call)
			if err != nil {
				return tools.Result{}, err
			}
			v, summary, err := run(deps(), call, a)
			if err != nil {
				return tools.Result{}, err
			}
			content := map[string]any{}
			if v != nil {
				content["result"] = v
			}
			return tools.Result{Content: content, Summary: summary}, nil
		}}
}

type serviceArgs struct {
	Domain string `json:"domain"`
	Tenant string `json:"tenant"`
	Limits
}

func serviceTools(deps func() Deps) []tools.Tool {
	return []tools.Tool{
		tool(deps, "mailService.show", "Look at a domain's mail service", "Mail on Axiom's servers for a domain, or for every domain when none is named: whose tenant uses it, how far it is prepared (state, note, checks), its limits and its mailboxes. For super administrators.",
			tools.EffectRead, object(domainArg, ""), func(d Deps, c tools.Call, a serviceArgs) (any, string, error) {
				if err := May(c.ServiceArgs); err != nil {
					return nil, "", err
				}
				if a.Domain == "" {
					all, err := Of(c.ServiceArgs, d, 0)
					return all, "Looked at every domain's mail", err
				}
				s, err := Get(c.ServiceArgs, d, a.Domain)
				return s, "Looked at the mail of " + a.Domain, err
			}),
		tool(deps, "mailService.enable", "Turn mail on for a domain", "Lets a tenant use Axiom's mail servers for a domain Axiom looks after (domain.add first): its records are written and checked, which takes some minutes, and its mail administrators can make mailboxes at once. A domain is one tenant's. For super administrators.",
			tools.EffectWrite, object(domainArg+`,"tenant":{"type":"string","description":"The tenant, by id or exact name"},`+limitArgs, `"domain","tenant"`), func(d Deps, c tools.Call, a serviceArgs) (any, string, error) {
				if err := May(c.ServiceArgs); err != nil {
					return nil, "", err
				}
				t, err := d.tenantOf(c.Context(), a.Tenant)
				if err != nil {
					return nil, "", err
				}
				s, err := Enable(c.ServiceArgs, d, a.Domain, t, a.Limits)
				return s, "Turned mail on for " + a.Domain, err
			}),
		tool(deps, "mailService.change", "Change a domain's mail service", "Changes the limits of a domain's mail, or turns its sending off and on. What is turned off sends nothing more, from the next message on; its mailboxes stay. For super administrators.",
			tools.EffectWrite, object(domainArg+","+limitArgs, `"domain"`), func(d Deps, c tools.Call, a serviceArgs) (any, string, error) {
				s, err := Change(c.ServiceArgs, d, a.Domain, a.Limits)
				return s, "Changed the mail of " + a.Domain, err
			}),
		tool(deps, "mailService.check", "Check a domain's mail now", "Asks for the check of a domain's mail now rather than at its time. For super administrators.",
			tools.EffectWrite, object(domainArg, `"domain"`), func(d Deps, c tools.Call, a serviceArgs) (any, string, error) {
				s, err := CheckSoon(c.ServiceArgs, d, a.Domain)
				return s, "Checking the mail of " + a.Domain, err
			}),
		tool(deps, "mailService.remove", "Remove a domain's mail service", "Ends a tenant's use of Axiom's mail servers for a domain, so another tenant can have it: refused while it has mailboxes. For super administrators.",
			tools.EffectWrite, object(domainArg, `"domain"`), func(d Deps, c tools.Call, a serviceArgs) (any, string, error) {
				return nil, "Removed the mail service of " + a.Domain, Remove(c.ServiceArgs, d, a.Domain)
			}),
	}
}

func mailboxTools(deps func() Deps) []tools.Tool {
	type addressed struct {
		Address string `json:"address"`
		Edit
	}
	shown := func(s Service, address string) (any, error) {
		i, err := at(s, address)
		if err != nil {
			return nil, err
		}
		return stateOf(s, s.Mailboxes[i]), nil
	}
	return []tools.Tool{
		tool(deps, "mailbox.list", "List mailboxes", "The tenant's domains and mailboxes on Axiom's mail servers, as the mail.service query gives them.",
			tools.EffectRead, object("", ""), func(d Deps, c tools.Call, _ struct{}) (any, string, error) {
				v, err := Look(c.ServiceArgs, d)
				return v, "Looked at the mailboxes", err
			}),
		tool(deps, "mailbox.create", "Make a mailbox", "Makes a mailbox on Axiom's mail servers in a domain turned on for this tenant: for a person (their user id), who connects it in Mail themselves, or shared when none is named. For the tenant's mail administrators.",
			tools.EffectWrite, object(domainArg+`,"name":{"type":"string","description":"The part before the @, such as maya"},`+titleArg+`,"person":{"type":"string","description":"The user id of the member it is for; left out for a shared one"},`+aliasArg, `"domain","name"`), func(d Deps, c tools.Call, a NewMailbox) (any, string, error) {
				s, m, err := Create(c.ServiceArgs, d, a)
				if err != nil {
					return nil, "", err
				}
				return stateOf(s, m), "Made " + m.Address, nil
			}),
		tool(deps, "mailbox.change", "Change a mailbox", "Changes a mailbox's name or other addresses, or turns it off and on. For the tenant's mail administrators.",
			tools.EffectWrite, object(addressArg+","+titleArg+","+aliasArg+`,"on":{"type":"boolean","description":"Whether it sends"}`, `"address"`), func(d Deps, c tools.Call, a addressed) (any, string, error) {
				s, err := ChangeMailbox(c.ServiceArgs, d, a.Address, a.Edit)
				if err != nil {
					return nil, "", err
				}
				v, err := shown(s, a.Address)
				return v, "Changed " + a.Address, err
			}),
		tool(deps, "mailbox.remove", "Remove a mailbox", "Removes a mailbox: it sends no more, and its addresses are free. For the tenant's mail administrators.",
			tools.EffectWrite, object(addressArg, `"address"`), func(d Deps, c tools.Call, a addressed) (any, string, error) {
				_, err := RemoveMailbox(c.ServiceArgs, d, a.Address)
				return nil, "Removed " + a.Address, err
			}),
	}
}
