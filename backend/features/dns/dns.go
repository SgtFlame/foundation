// Package dns is the contract for the services that hold a domain's zone
// (forge 23k-2): dns.zone@1, which Azure DNS (dns/azure) and the DNS test
// server (dns/dnstest) implement over a Backend, so records are planned
// the same way whoever holds them. Every type passes dns/contracttest.
//
// Axiom changes only its own records: each set it writes carries its
// owner, and one made by hand is shown and left as it is (Plan).
package dns

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The contract's reference.
const (
	ContractID  = "dns.zone"
	ContractRef = "dns.zone@1"
)

// Zone is a domain a service holds.
type Zone struct {
	// ID is the service's own.
	ID   string `json:"id"`
	Name string `json:"name"`
	// NameServers are the servers the domain's registrar must name.
	NameServers []string `json:"nameServers"`
}

// Applied is records.apply's result.
type Applied struct {
	Outcomes []Outcome `json:"outcomes"`
	// Records are the zone's afterwards.
	Records []Record `json:"records"`
}

// ApplyArgs are records.apply's arguments.
type ApplyArgs struct {
	Zone   string    `json:"zone"`
	Set    []Want    `json:"set,omitempty"`
	Remove []Removal `json:"remove,omitempty"`
	Dry    bool      `json:"dry,omitempty"`
}

// Backend is one account at a service, as the contract needs it. Zones
// are named by their domain; records come normalized (a type the contract
// does not write comes as it is, without an owner).
type Backend interface {
	Check(ctx context.Context) error
	Zones(ctx context.Context) ([]Zone, error)
	// Zone answers notFound for a domain the account has no zone of.
	Zone(ctx context.Context, name string) (Zone, error)
	// Create makes a zone; one made meanwhile is a conflict.
	Create(ctx context.Context, name string) (Zone, error)
	Records(ctx context.Context, z Zone) ([]Record, error)
	// Put writes a set whole over the revision it carries (none: there must
	// be none yet), else answers conflict.
	Put(ctx context.Context, z Zone, r Record) error
	Delete(ctx context.Context, z Zone, r Record) error
}

// Code is a connector error's code, empty for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Session serves dns.zone@1 over a Backend.
type Session struct{ B Backend }

// Close does nothing: backends hold no connection.
func (Session) Close() error { return nil }

// tries is how often a plan is made again when records changed meanwhile.
const tries = 4

// Call runs one operation.
func (s Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ApplyArgs
		Name string `json:"name"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, bad("the arguments are not valid: %v", err)
		}
	}
	name := in.Zone
	if op == "zone.get" || op == "zone.ensure" {
		name = in.Name
	}
	if op != "check" && op != "zone.list" {
		n, err := ZoneName(name)
		if err != nil {
			return nil, err
		}
		name = n
	}
	switch op {
	case "check":
		if err := s.B.Check(ctx); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "zone.list":
		zs, err := s.B.Zones(ctx)
		if err != nil {
			return nil, err
		}
		if zs == nil {
			zs = []Zone{}
		}
		return json.Marshal(map[string]any{"zones": zs})
	case "zone.get":
		z, err := s.B.Zone(ctx, name)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"zone": z})
	case "zone.ensure":
		z, err := s.B.Zone(ctx, name)
		made := false
		if Code(err) == connectors.CodeNotFound {
			z, err = s.B.Create(ctx, name)
			made = err == nil
			if Code(err) == connectors.CodeConflict {
				z, err = s.B.Zone(ctx, name)
			}
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"zone": z, "made": made})
	case "records.list":
		z, err := s.B.Zone(ctx, name)
		if err != nil {
			return nil, err
		}
		rs, err := s.B.Records(ctx, z)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"records": nonNil(rs)})
	case "records.apply":
		in.Zone = name
		out, err := s.apply(ctx, in.ApplyArgs)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "no operation %q", op)
}

func nonNil(rs []Record) []Record {
	if rs == nil {
		return []Record{}
	}
	return rs
}

// apply plans over what is there and writes it. A set changed since it was
// read is a conflict: everything is read and planned again, so what
// somebody wrote meanwhile is not written over. The outcomes are the first
// that say something was done.
func (s Session) apply(ctx context.Context, a ApplyArgs) (Applied, error) {
	z, err := s.B.Zone(ctx, a.Zone)
	if err != nil {
		return Applied{}, err
	}
	var done []Outcome
	for try := 1; ; try++ {
		have, err := s.B.Records(ctx, z)
		if err != nil {
			return Applied{}, err
		}
		put, del, out, err := Plan(have, a.Set, a.Remove)
		if err != nil {
			return Applied{}, err
		}
		if done == nil {
			done = out
		}
		for i := range out {
			if out[i].Outcome != Same {
				done[i] = out[i]
			}
		}
		if a.Dry || len(put)+len(del) == 0 {
			return Applied{Outcomes: nonNilOutcomes(done), Records: nonNil(have)}, nil
		}
		if try > tries {
			return Applied{}, connectors.Errorf(connectors.CodeUnavailable, "%s's records do not stay as they are written", a.Zone)
		}
		// What gives way goes first: a CNAME stands alone at its name
		for _, r := range del {
			if err = s.B.Delete(ctx, z, r); err != nil {
				break
			}
		}
		for _, r := range put {
			if err != nil {
				break
			}
			err = s.B.Put(ctx, z, r)
		}
		if err != nil && (Code(err) != connectors.CodeConflict || try == tries) {
			return Applied{}, err
		}
	}
}

func nonNilOutcomes(o []Outcome) []Outcome {
	if o == nil {
		return []Outcome{}
	}
	return o
}

func obj(props string, required ...string) json.RawMessage {
	r := ""
	if len(required) > 0 {
		b, _ := json.Marshal(required)
		r = `,"required":` + string(b)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `}` + r + `}`)
}

const (
	zoneSchema = `{"type":"object","description":"A domain the service holds","properties":{
  "id":{"type":"string","description":"The service's id for it"},
  "name":{"type":"string","description":"The domain, such as example.com"},
  "nameServers":{"type":"array","items":{"type":"string"},"description":"The name servers the domain's registrar must name for the zone to answer"}},"required":["id","name","nameServers"]}`
	nameProp   = `"name":{"type":"string","description":"The name within the zone, such as www, or @ for the domain itself"}`
	typeProp   = `"type":{"type":"string","description":"The record type: A, AAAA, CAA, CNAME, MX, NS, SRV or TXT"}`
	valuesProp = `"values":{"type":"array","items":{"type":"string"},"description":"Its values as a zone file has them: 192.0.2.1, 10 mail.example.com, 0 issue letsencrypt.org; a TXT's whole text without quotes"}`
	ttlProp    = `"ttl":{"type":"integer","description":"Seconds others may keep it, 60 to 604800; 3600 for a new one when left out"}`
	ownerProp  = `"owner":{"type":"string","description":"The part of Axiom that keeps the whole set, such as mail; empty for one made by hand or shared with one"}`

	recordSchema = `{"type":"object","description":"Every record of one type at one name","properties":{
  ` + nameProp + `,` + typeProp + `,` + ttlProp + `,` + valuesProp + `,` + ownerProp + `,
  "revision":{"type":"string","description":"The service's mark of this state of it"}},"required":["name","type","values"]}`
	takeProp = `"take":{"type":"boolean","description":"Replace or remove one made by hand, which is otherwise left as it is; only when a person said so"}`
)

// Contract is dns.zone@1.
func Contract() connectors.Contract {
	errs := []string{connectors.CodeInvalid, connectors.CodeNotFound, connectors.CodeAuth, connectors.CodeConflict, connectors.CodeRateLimited, connectors.CodeUnavailable}
	zone := json.RawMessage(`{"zone":{"id":"z1","name":"example.com","nameServers":["ns1.dns.test","ns2.dns.test"]}}`)
	zoneArg := `"zone":{"type":"string","description":"The domain, such as example.com"}`
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "DNS zones", Description: "Holds the DNS zones of domains: lists them, makes one for a domain, and reads and changes its records. Axiom's own records are marked and are the only ones changed; one made by hand is left as it is unless a person says to replace it. A domain's SPF record is one, to which what Axiom needs is added. Nothing deletes a zone.", Tags: []string{"infrastructure", "dns", "domain", "mail"}},
		Operations: []connectors.Operation{
			{
				ID: "zone.list", Title: "List zones", Description: "Every domain the account holds, with its name servers.",
				Effect: connectors.EffectRead, Args: obj(``), Result: obj(`"zones":{"type":"array","items":`+zoneSchema+`,"description":"The zones"}`, "zones"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"zones":[{"id":"z1","name":"example.com","nameServers":["ns1.dns.test","ns2.dns.test"]}]}`)}},
				Errors:   errs,
			},
			{
				ID: "zone.get", Title: "Get a zone", Description: "A domain's zone and its name servers; notFound when the account has none.",
				Effect: connectors.EffectRead, Args: obj(`"name":{"type":"string","description":"The domain, such as example.com"}`, "name"), Result: obj(`"zone":`+zoneSchema, "zone"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"name":"example.com"}`), Result: zone}}, Errors: errs,
			},
			{
				ID: "zone.ensure", Title: "Make a zone", Description: "The domain's zone, made when the account has none. It answers nobody until the domain's registrar names its name servers.",
				Effect: connectors.EffectWrite, Args: obj(`"name":{"type":"string","description":"The domain, such as example.com"}`, "name"),
				Result:   obj(`"zone":`+zoneSchema+`,"made":{"type":"boolean","description":"Whether it was made now"}`, "zone", "made"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"name":"example.com"}`), Result: json.RawMessage(`{"zone":{"id":"z1","name":"example.com","nameServers":["ns1.dns.test","ns2.dns.test"]},"made":true}`)}}, Errors: errs,
			},
			{
				ID: "records.list", Title: "List records", Description: "Every record set of a zone, with whose it is.",
				Effect: connectors.EffectRead, Args: obj(zoneArg, "zone"), Result: obj(`"records":{"type":"array","items":`+recordSchema+`,"description":"The record sets"}`, "records"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"zone":"example.com"}`), Result: json.RawMessage(`{"records":[{"name":"@","type":"MX","ttl":3600,"values":["10 mail.example.com"],"owner":"mail","revision":"4"}]}`)}}, Errors: errs,
			},
			{
				ID: "records.apply", Title: "Change records", Description: "Brings record sets to what is wanted and removes others: doing it again changes nothing. A set made by hand with other values is kept, and its outcome says so. Texts of a TXT set are added beside the others there; an SPF record is added to the domain's one.",
				Effect: connectors.EffectWrite,
				Args: obj(zoneArg+`,
  "set":{"type":"array","description":"The sets to have","items":{"type":"object","properties":{`+nameProp+`,`+typeProp+`,`+ttlProp+`,`+valuesProp+`,`+ownerProp+`,`+takeProp+`},"required":["name","type","values"]}},
  "remove":{"type":"array","description":"The sets to have no more","items":{"type":"object","properties":{`+nameProp+`,`+typeProp+`,"values":{"type":"array","items":{"type":"string"},"description":"For a TXT set, the texts to remove from it; the whole set when left out"},`+takeProp+`},"required":["name","type"]}},
  "dry":{"type":"boolean","description":"Only say what would happen"}`, "zone"),
				Result: obj(`"outcomes":{"type":"array","description":"What was done, the removed ones first","items":{"type":"object","properties":{`+nameProp+`,`+typeProp+`,
    "outcome":{"type":"string","enum":["same","made","changed","removed","kept"],"description":"same: it was as wanted; kept: one made by hand stands in the way"},
    "found":{"type":"array","items":{"type":"string"},"description":"What was there before"},
    "why":{"type":"string","description":"Why it was kept"}},"required":["name","type","outcome"]}},
  "records":{"type":"array","items":`+recordSchema+`,"description":"The zone's record sets afterwards"}`, "outcomes", "records"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"zone":"example.com","set":[{"name":"@","type":"MX","values":["10 mail.example.com"],"owner":"mail"}]}`),
					Result: json.RawMessage(`{"outcomes":[{"name":"@","type":"MX","outcome":"made"}],"records":[{"name":"@","type":"MX","ttl":3600,"values":["10 mail.example.com"],"owner":"mail","revision":"1"}]}`)}}, Errors: errs,
			},
			{
				ID: "check", Title: "Check", Description: "Signs in and reads the zones: whether the connection's credentials work.",
				Effect: connectors.EffectRead, Args: obj(``), Result: obj(`"ok":{"type":"boolean","description":"Always true: a failure is an error"}`, "ok"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors:   []string{connectors.CodeAuth, connectors.CodeUnavailable},
			},
		},
	}
}

// Contribute registers dns.zone@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, "dns", []connectors.Contract{Contract()}, nil)
}
