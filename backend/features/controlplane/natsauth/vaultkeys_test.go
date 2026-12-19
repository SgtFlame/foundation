package natsauth

import (
	"errors"
	"os"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/secrets/vault"
	"github.com/SgtFlame/foundation/backend/features/secrets/vault/vaulttest"
)

// TestVaultKeysRoundTrip (forge 23e-3a): a deployment saved in Vault loads
// again with the same accounts and still mints users; a missing key is
// os.ErrNotExist, so a deployment whose operator seed is offline loads.
func TestVaultKeysRoundTrip(t *testing.T) {
	f := vaulttest.New(t)
	c, err := vault.New(f.URL, f.Token)
	if err != nil {
		t.Fatal(err)
	}
	k := VaultKeys{KV: c.KV("foundation"), Path: "nats"}
	if _, err := k.Get("operator.jwt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing key: %v, want os.ErrNotExist", err)
	}
	d, err := Init("axiom")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Save(k); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Value("nats/operator.nk"); !ok {
		t.Fatal("the operator's seed is not at nats/operator.nk")
	}
	got, err := Load(k)
	if err != nil {
		t.Fatal(err)
	}
	if got.Operator.JWT != d.Operator.JWT || len(got.Accounts) != len(d.Accounts) {
		t.Fatalf("loaded %d accounts, operator %q; saved %d", len(got.Accounts), got.Operator.Name, len(d.Accounts))
	}
	if _, err := got.Account(App).NewUser("serve", Everything, 0); err != nil {
		t.Fatalf("minting from Vault's keys: %v", err)
	}

	// the operator's seed taken offline
	offline := VaultKeys{KV: c.KV("foundation"), Path: "nats"}
	if err := c.KV("foundation").Delete(t.Context(), "nats/operator.nk"); err != nil {
		t.Fatal(err)
	}
	d2, err := Load(offline)
	if err != nil {
		t.Fatalf("loading without operator.nk: %v", err)
	}
	if d2.Operator.Key != nil {
		t.Fatal("the operator's key loaded although it is gone")
	}
}

// TestOpenKeys: "" is no keys, a path a directory, vault:<path> Vault's,
// from UseVault or else the environment.
func TestOpenKeys(t *testing.T) {
	if k, err := OpenKeys(""); k != nil || err != nil {
		t.Fatalf(`OpenKeys(""): %v, %v`, k, err)
	}
	if k, _ := OpenKeys("/tmp/keys"); k != DirKeys("/tmp/keys") {
		t.Fatalf("a directory: %#v", k)
	}
	if _, err := OpenKeys("vault:"); err == nil {
		t.Fatal("vault: with no folder was accepted")
	}

	f := vaulttest.New(t)
	t.Setenv("VAULT_ADDR", f.URL)
	t.Setenv("VAULT_TOKEN", f.Token)
	vaultKV.Lock()
	saved := vaultKV.set
	vaultKV.set = false
	vaultKV.Unlock()
	t.Cleanup(func() { vaultKV.Lock(); vaultKV.set = saved; vaultKV.Unlock() })
	k, err := OpenKeys("vault:nats")
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Put("trust.conf", []byte("operator: x")); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.Value("nats/trust.conf"); v != "operator: x" {
		t.Fatalf("stored %q", v)
	}

	t.Setenv("VAULT_TOKEN", "")
	if _, err := OpenKeys("vault:nats"); err == nil {
		t.Fatal("no Vault in the environment was accepted")
	}
}
