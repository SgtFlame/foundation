package forwards

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

const (
	refArg    = `"forward":{"type":"string","description":"The forward: its port when only one has it, else its id from forward.list"}`
	fieldArgs = `
  "name":{"type":"string","description":"What it is for, such as IMAP"},
  "port":{"type":"integer","minimum":1,"maximum":65535,"description":"The host's TCP port, such as 993"},
  "instance":{"type":"string","description":"The container it goes to, by name or record id"},
  "targetPort":{"type":"integer","minimum":1,"maximum":65535,"description":"The container's port; the same as the host's when left out"},
  "serverName":{"type":"string","description":"Only for TLS clients asking for this name, such as mail.example.com, so several containers share the port; empty for every connection"},
  "clientAddress":{"type":"boolean","description":"Send the client's address first, as the PROXY protocol does; only for a service that expects it"},
  "allowFrom":{"type":"array","items":{"type":"string"},"description":"The networks that may connect, such as 10.99.0.0/24; everyone when empty"},
  "maxConnections":{"type":"integer","minimum":0,"description":"The most connections at once (1000 when 0)"},
  "maxPerAddress":{"type":"integer","minimum":0,"description":"The most connections at once from one address (100 when 0)"},
  "enabled":{"type":"boolean","description":"Whether it forwards; off closes its connections"}`
)

type toolArgs struct {
	Forward string `json:"forward"`
	Change
}

func object(props, required string) json.RawMessage {
	if props == "" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":[` + required + `]}`)
}

// Contribute registers the forward.* tools and calls.
func Contribute(reg *extensions.Registry, deps func() Deps) {
	tool := func(id, title, description string, effect tools.Effect, input json.RawMessage, run func(Deps, tools.Call, toolArgs) (string, any, string, error)) {
		infra.RegisterToolAndCall(reg, tools.Tool{Descriptor: extensions.Descriptor{ID: "forward." + id, Order: 740, Source: source}, Title: title, Description: description, Input: input, Effect: effect, Timeout: 2 * time.Minute,
			Run: func(call tools.Call) (tools.Result, error) {
				a, err := tools.Decode[toolArgs](call)
				if err != nil {
					return tools.Result{}, err
				}
				d := deps()
				d.Reg = reg
				key, v, summary, err := run(d, call, a)
				if err != nil {
					return tools.Result{}, err
				}
				content := map[string]any{}
				raw, _ := json.Marshal(map[string]any{key: v})
				_ = json.Unmarshal(raw, &content)
				return tools.Result{Content: content, Summary: summary}, nil
			}})
	}
	said := func(verb string, f Forward) string {
		return fmt.Sprintf("%s port %d to %s", verb, f.Port, f.InstanceName)
	}
	tool("list", "List forwarded ports", "The TCP ports of the deployment's hosts that go to containers: each with its container and port there, whether it listens (or why it does not), how many connections it has and whether the internet reaches it.",
		tools.EffectRead, object("", ""), func(d Deps, c tools.Call, _ toolArgs) (string, any, string, error) {
			all, err := List(c.ServiceArgs, d)
			return "forwards", all, fmt.Sprintf("%d forwarded port(s)", len(all)), err
		})
	tool("add", "Forward a port to a container", "Has a host's TCP port go to a container beside it, within a second and without a restart. The internet reaches it only once forward.open let the port in at the host's provider.",
		tools.EffectWrite, object(fieldArgs, `"port","instance"`), func(d Deps, c tools.Call, a toolArgs) (string, any, string, error) {
			f, err := Add(c.ServiceArgs, d, a.Change)
			return "forward", f, said("Forwarded", f), err
		})
	tool("change", "Change a forwarded port", "Changes the given fields of a forward: its port, its container, who may connect, on or off. New connections follow at once; those open stay where they are.",
		tools.EffectWrite, object(refArg+","+fieldArgs, `"forward"`), func(d Deps, c tools.Call, a toolArgs) (string, any, string, error) {
			f, err := Edit(c.ServiceArgs, d, a.Forward, a.Change)
			return "forward", f, said("Changed", f), err
		})
	tool("remove", "Stop forwarding a port", "Removes a forward and closes its connections. Its port stays let in at the host's provider, with nothing behind it, until forward.close.",
		tools.EffectWrite, object(refArg, `"forward"`), func(d Deps, c tools.Call, a toolArgs) (string, any, string, error) {
			f, err := Remove(c.ServiceArgs, d, a.Forward)
			return "forward", f, said("No longer forward", f), err
		})
	reach := func(open bool) func(Deps, tools.Call, toolArgs) (string, any, string, error) {
		return func(d Deps, c tools.Call, a toolArgs) (string, any, string, error) {
			r, err := Reachable(c.ServiceArgs, d, a.Forward, open)
			state := map[bool]string{true: "open to the internet", false: "closed to the internet"}[open]
			summary := fmt.Sprintf("Port %d is %s already", r.Forward.Port, state)
			if r.Plan != "" {
				summary = fmt.Sprintf("Port %d will be %s in a moment (plan %s)", r.Forward.Port, state, r.Plan)
			}
			return "reach", r, summary, err
		}
	}
	tool("open", "Open a port to the internet", "Lets a forward's port in at the host's provider, so anyone on the internet reaches the container behind it: the host pool's inboundPorts changed, committed, planned and applied, only when that is all the plan does.",
		tools.EffectWrite, object(refArg, `"forward"`), reach(true))
	tool("close", "Close a port to the internet", "Has the host's provider let a forward's port in no more; it still answers on the private networks. Do this before removing a forward the internet reached.",
		tools.EffectWrite, object(refArg, `"forward"`), reach(false))
}
