package azure_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/dns/azure"
	"github.com/SgtFlame/foundation/backend/features/dns/azure/azuresim"
	"github.com/SgtFlame/foundation/backend/features/dns/contracttest"
)

func open(t *testing.T, s *azuresim.Server, secret, zones string) contracttest.Caller {
	t.Helper()
	settings, _ := json.Marshal(map[string]string{"tenantId": azuresim.Tenant, "clientId": azuresim.Client, "clientSecret": secret, "subscriptionId": azuresim.Subscription, "resourceGroup": azuresim.Group, "zones": zones})
	ctx := adapter.Context{Context: context.Background()}
	sess, err := azure.Impl(arm.Options{Login: s.URL, Management: s.URL}).Open(ctx, adapter.Connection{ID: "c", Type: azure.TypeID, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return sess.Call(ctx, op, raw)
	}
}

func zonePath(group, name string) string {
	return "/subscriptions/" + azuresim.Subscription + "/resourceGroups/" + group + "/providers/Microsoft.Network/dnszones/" + name
}

func TestContractSuite(t *testing.T) {
	s := azuresim.Start(t)
	contracttest.Run(t, open(t, s, azuresim.Secret, ""), contracttest.Options{Domain: "example.com", ByHand: func(zone string, r dns.Record) {
		p := map[string]any{"TTL": r.TTL}
		if r.Type == "CNAME" {
			p["CNAMERecord"] = map[string]string{"cname": r.Values[0] + "."}
		} else {
			var l []map[string]any
			for _, v := range r.Values {
				l = append(l, map[string]any{"value": []string{v[:3], v[3:]}})
			}
			p["TXTRecords"] = l
		}
		s.Put(zonePath(azuresim.Group, zone)+"/"+r.Type+"/"+r.Name, p)
	}})
}

// A zone kept in another resource group is found there and never made
// again; a wrong secret says so; an alias and other metadata are kept.
func TestElsewhere(t *testing.T) {
	s := azuresim.Start(t)
	home := s.AddZone(azuresim.Elsewhere, "home.example")
	s.Put(home+"/A/@", map[string]any{"TTL": 60, "metadata": map[string]string{"axiom": "mail"}, "targetResource": map[string]string{"id": "/subscriptions/x/publicIPAddresses/front"}})
	s.Put(home+"/TXT/note", map[string]any{"TTL": 60, "metadata": map[string]string{"by": "ada"}, "TXTRecords": []map[string]any{{"value": []string{"a"}}}})
	call := open(t, s, azuresim.Secret, "Home.example = "+azuresim.Elsewhere)
	raw, err := call("zone.ensure", map[string]string{"name": "home.example"})
	if err != nil || !strings.Contains(string(raw), `"made":false`) || !strings.Contains(string(raw), `"ns1-01.azure-dns.com"`) {
		t.Fatal(string(raw), err)
	}
	raw, err = call("records.apply", dns.ApplyArgs{Zone: "home.example", Set: []dns.Want{
		{Record: dns.Record{Name: "@", Type: "A", Values: []string{"192.0.2.1"}}}, {Record: dns.Record{Name: "note", Type: "TXT", Values: []string{"b"}, Owner: "mail"}}}})
	if err != nil || !strings.Contains(string(raw), `"kept","found":["alias of front"]`) {
		t.Fatal(string(raw), err)
	}
	if p := s.Properties(home + "/TXT/note"); len(p["TXTRecords"].([]any)) != 2 || p["metadata"].(map[string]any)["by"] != "ada" || p["TTL"] != 60.0 {
		t.Fatal(p)
	}
	if _, err := open(t, s, "wrong", "")("check", nil); dns.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
}

// What somebody writes between Axiom's read and its write is not written
// over: it is read again and planned anew.
func TestChangedMeanwhile(t *testing.T) {
	s := azuresim.Start(t)
	z := s.AddZone(azuresim.Group, "example.com")
	call := open(t, s, azuresim.Secret, "")
	once := false
	s.Before = func(method, path string) {
		if method == "PUT" && !once {
			once = true
			s.Put(z+"/TXT/@", map[string]any{"TTL": 60, "TXTRecords": []map[string]any{{"value": []string{"theirs"}}}})
		}
	}
	raw, err := call("records.apply", dns.ApplyArgs{Zone: "example.com", Set: []dns.Want{{Record: dns.Record{Name: "@", Type: "TXT", Values: []string{"ours"}, Owner: "mail"}}}})
	if err != nil || !once {
		t.Fatal(string(raw), err)
	}
	if p := s.Properties(z + "/TXT/@"); len(p["TXTRecords"].([]any)) != 2 {
		t.Fatal(p)
	}
}
