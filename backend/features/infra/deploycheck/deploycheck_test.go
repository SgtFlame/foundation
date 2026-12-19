package deploycheck

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func script(t *testing.T) string {
	dir, err := filepath.Abs("../../../scripts/deploy")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBootstrapTwice(t *testing.T) {
	rep, err := Check(context.Background(), script(t), "--dns-zone", "trafnoai.com")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("%s", strings.Join(rep.Problems(), "\n"))
	}
	first := strings.Join(rep.Runs[0].Changes, "\n")
	for _, want := range []string{"az login", "provider register Microsoft.KeyVault", "group create axiom-core-westus2", "keyvault create axiom-00000000",
		"role assignment create Key Vault Crypto Officer", "keyvault key create", "identity create", "role assignment create Key Vault Crypto User",
		"rest put budget", "ssh-keygen", "ad sp create-for-rbac", "connect create", "network dns zone create trafnoai.com"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first run did not %q:\n%s", want, first)
		}
	}
	for _, want := range []string{"AZURE_KEY_VAULT=axiom-00000000", "AZURE_UNSEAL_IDENTITY=/identities/axiom-vault-unseal", "AXIOM_CONNECTION=conn-1", `AZURE_DNS_ZONES="trafnoai.com"`} {
		if !strings.Contains(rep.State, want) {
			t.Errorf("azure.env lacks %q:\n%s", want, rep.State)
		}
	}
	if !strings.Contains(rep.Runs[0].Output, "ns1-01.azure-dns.com") {
		t.Errorf("the name servers were not printed:\n%s", rep.Runs[0].Output)
	}
	for _, want := range []string{"inboundPorts=22/tcp,80/tcp,443/tcp,51820/udp", "osDiskType=StandardSSD_LRS", "osDiskSizeGB=128", "identityId=/identities/axiom-vault-unseal", "clientId=app-1"} {
		if !strings.Contains(rep.Connection, want) {
			t.Errorf("the connection lacks %q:\n%s", want, rep.Connection)
		}
	}
}

func TestRotate(t *testing.T) {
	rep, err := Check(context.Background(), script(t), "--rotate")
	if err != nil {
		t.Fatal(err)
	}
	// --rotate makes a new secret every run, so the second run changes the
	// service principal and the connection, and nothing else.
	if len(rep.Runs) != 2 || rep.Runs[1].Err != "" || rep.Leaked {
		t.Fatalf("%+v", rep)
	}
	if got := strings.Join(rep.Runs[1].Changes, "; "); got != "az ad sp create-for-rbac; connect update" {
		t.Fatalf("the second run changed %q", got)
	}
}

func TestRefusals(t *testing.T) {
	rep, err := Check(context.Background(), script(t), "--prefix", "Bad_Prefix")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Runs[0].Err == "" || !strings.Contains(rep.Runs[0].Output, "--prefix") {
		t.Fatalf("a bad prefix was not refused: %+v", rep.Runs[0])
	}
}

func TestHostSeedTwice(t *testing.T) {
	rep, err := CheckHostSeed(context.Background(), script(t), "--acme-email", "", "--wg-peer", "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg==10.99.0.2")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("%s", strings.Join(rep.Problems(), "\n"))
	}
	first := strings.Join(rep.Runs[0].Changes, "\n")
	for _, want := range []string{"dns add-record 20.1.2.3", "gh release download", "ssh vault-init", "keyvault secret set vault-recovery-keys", "ssh setup"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first run did not %q:\n%s", want, first)
		}
	}
	if !strings.Contains(rep.Runs[0].Output, "HOSTWGKEY=") || !strings.Contains(rep.Runs[0].Output, "Endpoint = 20.1.2.3:51820") {
		t.Errorf("no WireGuard settings were printed:\n%s", rep.Runs[0].Output)
	}
}
