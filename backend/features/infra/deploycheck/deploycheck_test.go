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
	rep, err := Check(context.Background(), script(t))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("%s", strings.Join(rep.Problems(), "\n"))
	}
	first := strings.Join(rep.Runs[0].Changes, "\n")
	for _, want := range []string{"az login", "provider register Microsoft.KeyVault", "group create axiom-core-westus2", "keyvault create axiom-00000000",
		"role assignment create Key Vault Crypto Officer", "keyvault key create", "identity create", "role assignment create Key Vault Crypto User",
		"rest put budget", "ssh-keygen", "ad sp create-for-rbac", "connect create"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first run did not %q:\n%s", want, first)
		}
	}
	for _, want := range []string{"AZURE_KEY_VAULT=axiom-00000000", "AZURE_UNSEAL_IDENTITY=/identities/axiom-vault-unseal", "AXIOM_CONNECTION=conn-1"} {
		if !strings.Contains(rep.State, want) {
			t.Errorf("azure.env lacks %q:\n%s", want, rep.State)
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
