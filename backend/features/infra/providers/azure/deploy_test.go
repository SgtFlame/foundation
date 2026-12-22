package azure_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/infra/providers"
	"github.com/SgtFlame/foundation/backend/features/infra/providers/azure"
)

// fakeARM answers sign-in, every PUT at once, and the VM and address GETs,
// keeping what each PUT sent by resource type.
type fakeARM struct {
	mu   sync.Mutex
	puts map[string]map[string]any
	sku  string // the storage account's
}

func (f *fakeARM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
		_, _ = io.WriteString(w, `{"access_token":"t","expires_in":3600}`)
	case r.Method == http.MethodPut:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		parts := strings.Split(r.URL.Path, "/")
		kind := "resourceGroups"
		if len(parts) >= 3 && strings.Contains(r.URL.Path, "/providers/") {
			kind = parts[len(parts)-2]
		}
		f.mu.Lock()
		f.puts[kind] = body
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodPatch:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.puts["patch"] = body
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(body)
	case strings.HasSuffix(r.URL.Path, "/resourceGroups/axiom-core-westus2/providers/Microsoft.Storage/storageAccounts/axiombackup1"):
		_, _ = io.WriteString(w, `{"name":"axiombackup1","sku":{"name":"`+f.sku+`"}}`)
	case strings.Contains(r.URL.Path, "/networkInterfaces/"):
		_, _ = io.WriteString(w, `{"name":"web-1-nic","location":"westus2","properties":{"ipConfigurations":[{"name":"ipconfig1","properties":{"privateIPAddress":"10.0.0.4"}}]}}`)
	case strings.Contains(r.URL.Path, "/virtualMachines/"):
		_, _ = io.WriteString(w, `{"name":"web-1","location":"westus2","tags":{"axiom-host":"web-1"},"properties":{"provisioningState":"Succeeded","hardwareProfile":{"vmSize":"Standard_B2as_v2"}}}`)
	case strings.Contains(r.URL.Path, "/publicIPAddresses/"):
		_, _ = io.WriteString(w, `{"properties":{"ipAddress":"20.1.2.3"}}`)
	default:
		http.NotFound(w, r)
	}
}

func deployBackend(t *testing.T, st azure.Settings) (*azure.Backend, *fakeARM) {
	t.Helper()
	f := &fakeARM{puts: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	st.TenantID, st.ClientID, st.ClientSecret, st.SubscriptionID, st.SSHPublicKey = "t", "c", "s", "sub", "ssh-ed25519 AAAA k"
	b, err := azure.New(st, azure.Options{Login: srv.URL, Management: srv.URL, HTTP: srv.Client(), Poll: -1})
	if err != nil {
		t.Fatal(err)
	}
	return b, f
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

// TestDeploymentSettings: the first deployment's VM (forge 23d-3) gets a
// security group with its ports, a Standard SSD of its size and Vault's
// identity.
func TestDeploymentSettings(t *testing.T) {
	id := "/subscriptions/sub/resourceGroups/axiom-core-westus2/providers/Microsoft.ManagedIdentity/userAssignedIdentities/axiom-vault-unseal"
	b, f := deployBackend(t, azure.Settings{InboundPorts: "22/tcp, 80/tcp,443/tcp,51820/udp,443/tcp", OSDiskType: "StandardSSD_LRS", OSDiskSizeGB: 128, IdentityID: id})
	h, err := b.Create(context.Background(), providers.CreateArgs{ID: "web-1", Size: "Standard_B2as_v2", Region: "westus2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Addresses) != 1 || h.Addresses[0] != "20.1.2.3" {
		t.Errorf("addresses = %v", h.Addresses)
	}
	rules, _ := dig(f.puts["networkSecurityGroups"], "properties", "securityRules").([]any)
	var got []string
	for _, r := range rules {
		got = append(got, dig(r, "properties", "destinationPortRange").(string)+"/"+dig(r, "properties", "protocol").(string))
	}
	if strings.Join(got, ",") != "22/Tcp,80/Tcp,443/Tcp,51820/Udp" {
		t.Errorf("rules = %v", got)
	}
	if nsg, _ := dig(f.puts["networkInterfaces"], "properties", "networkSecurityGroup", "id").(string); !strings.HasSuffix(nsg, "/networkSecurityGroups/web-1-nsg") {
		t.Errorf("the interface's security group = %q", nsg)
	}
	disk := dig(f.puts["virtualMachines"], "properties", "storageProfile", "osDisk")
	if dig(disk, "managedDisk", "storageAccountType") != "StandardSSD_LRS" || dig(disk, "diskSizeGB") != float64(128) {
		t.Errorf("os disk = %v", disk)
	}
	ident := dig(f.puts["virtualMachines"], "identity")
	if dig(ident, "type") != "UserAssigned" || dig(ident, "userAssignedIdentities", id) == nil {
		t.Errorf("identity = %v", ident)
	}
}

// TestDefaultsUnchanged: without the new settings no security group,
// Premium_LRS and no identity, as recorded.
func TestDefaultsUnchanged(t *testing.T) {
	b, f := deployBackend(t, azure.Settings{})
	if _, err := b.Create(context.Background(), providers.CreateArgs{ID: "web-1", Size: "Standard_D2s_v3", Region: "westus2"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.puts["networkSecurityGroups"]; ok {
		t.Error("a security group was made")
	}
	if dig(f.puts["networkInterfaces"], "properties", "networkSecurityGroup") != nil {
		t.Error("the interface has a security group")
	}
	if dig(f.puts["virtualMachines"], "properties", "storageProfile", "osDisk", "managedDisk", "storageAccountType") != "Premium_LRS" || dig(f.puts["virtualMachines"], "identity") != nil {
		t.Errorf("vm = %v", f.puts["virtualMachines"])
	}
}

func TestBadDeploymentSettings(t *testing.T) {
	for _, st := range []azure.Settings{{InboundPorts: "22"}, {InboundPorts: "70000/tcp"}, {InboundPorts: "22/icmp"}, {IdentityID: "axiom-vault-unseal"}} {
		st.TenantID, st.ClientID, st.ClientSecret, st.SubscriptionID, st.SSHPublicKey = "t", "c", "s", "sub", "k"
		if _, err := azure.New(st, azure.Options{}); connectors.AsError(err).Code != connectors.CodeInvalid {
			t.Errorf("%+v = %v, want invalid", st, err)
		}
	}
}

// TestHostPorts (forge 23e-3d): a host's own ports replace the setting
// and are tagged on its VM; SetPorts puts the security group with exactly
// the new rules, links it to the interface as Azure gave it, and tags the
// VM, keeping its other tags.
func TestHostPorts(t *testing.T) {
	b, f := deployBackend(t, azure.Settings{InboundPorts: "22/tcp"})
	if _, err := b.Create(context.Background(), providers.CreateArgs{ID: "web-1", Size: "Standard_B2as_v2", Region: "westus2", InboundPorts: "443/tcp,51820/udp"}); err != nil {
		t.Fatal(err)
	}
	if n := len(dig(f.puts["networkSecurityGroups"], "properties", "securityRules").([]any)); n != 2 {
		t.Errorf("rules = %d", n)
	}
	if tag := dig(f.puts["virtualMachines"], "tags", azure.PortsTag); tag != "443/tcp,51820/udp" {
		t.Errorf("vm ports tag = %v", tag)
	}
	f.puts = map[string]map[string]any{}
	if _, err := b.SetPorts(context.Background(), "web-1", "51820/udp, 443/tcp"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range dig(f.puts["networkSecurityGroups"], "properties", "securityRules").([]any) {
		got = append(got, dig(r, "properties", "destinationPortRange").(string))
	}
	if strings.Join(got, ",") != "51820,443" {
		t.Errorf("rules = %v", got)
	}
	nic := f.puts["networkInterfaces"]
	if nsg, _ := dig(nic, "properties", "networkSecurityGroup", "id").(string); !strings.HasSuffix(nsg, "/networkSecurityGroups/web-1-nsg") {
		t.Errorf("the interface's security group = %q", nsg)
	}
	if ip := dig(nic, "properties", "ipConfigurations"); ip == nil || !strings.Contains(fmt.Sprint(ip), "10.0.0.4") {
		t.Errorf("the interface lost its address: %v", nic)
	}
	if tags := dig(f.puts["patch"], "tags"); dig(tags, azure.PortsTag) != "51820/udp,443/tcp" || dig(tags, azure.HostTag) != "web-1" {
		t.Errorf("vm tags = %v", tags)
	}
	if _, err := b.SetPorts(context.Background(), "web-1", ""); connectors.AsError(err).Code != connectors.CodeInvalid {
		t.Errorf("no ports = %v", err)
	}
}

// TestStorageCopies (forge 23d-7c): the backup storage's copy in the
// paired region is turned on and off, and left alone when it already is
// as asked.
func TestStorageCopies(t *testing.T) {
	b, f := deployBackend(t, azure.Settings{ResourceGroupPrefix: "axiom", Location: "westus2"})
	for _, c := range []struct {
		have   string
		second bool
		want   string
		sent   bool
	}{
		{"Standard_GRS", false, "Standard_LRS", true}, {"Standard_LRS", true, "Standard_GRS", true}, {"Standard_GRS", true, "Standard_GRS", false},
		{"Standard_RAGRS", true, "Standard_RAGRS", false}, {"Standard_RAGRS", false, "Standard_LRS", true}, {"Standard_ZRS", true, "Standard_GZRS", true},
	} {
		f.sku, f.puts = c.have, map[string]map[string]any{}
		got, err := b.SetCopies(context.Background(), "axiombackup1", c.second)
		if err != nil || got.Copies != c.want || got.SecondRegion != c.second {
			t.Errorf("%s, second region %v = %+v %v, want %s", c.have, c.second, got, err, c.want)
		}
		if sent := dig(f.puts["patch"], "sku", "name"); (sent != nil) != c.sent || c.sent && sent != c.want {
			t.Errorf("%s, second region %v sent %v", c.have, c.second, sent)
		}
	}
	f.sku = "Premium_LRS"
	if _, err := b.SetCopies(context.Background(), "axiombackup1", true); connectors.AsError(err).Code != connectors.CodeNotSupported {
		t.Errorf("premium storage = %v", err)
	}
	if _, err := b.SetCopies(context.Background(), "nobody", true); connectors.AsError(err).Code != connectors.CodeNotFound {
		t.Errorf("a missing account = %v", err)
	}
	if _, err := b.SetCopies(context.Background(), "../x", true); connectors.AsError(err).Code != connectors.CodeInvalid {
		t.Errorf("a bad name = %v", err)
	}
}
