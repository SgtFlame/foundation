package ctl

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
)

type dirStore string

func (d dirStore) Get(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(d), name))
}
func (d dirStore) Put(name string, v []byte) error {
	return os.WriteFile(filepath.Join(string(d), name), v, 0o600)
}

// TestSigningKeyInStore (forge 23e-3a): the script signing key is made once
// in a store and read back the same; it reads the file LoadOrMakeSigningKey
// wrote, so moving the keys changes no key.
func TestSigningKeyInStore(t *testing.T) {
	dir := t.TempDir()
	k1, err := LoadOrMakeSigningKeyIn(dirStore(dir), "script-signing.key")
	if err != nil {
		t.Fatal(err)
	}
	k2, err := LoadOrMakeSigningKey(filepath.Join(dir, "script-signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	if !k1.Equal(k2) {
		t.Fatal("the store's key and the file's differ")
	}
	k3, err := LoadOrMakeSigningKeyIn(dirStore(dir), "script-signing.key")
	if err != nil || !k3.Equal(k1) {
		t.Fatalf("a second load made a new key (%v)", err)
	}
}

// TestInitDeployment: a new deployment's keys, trust lines and creds are
// written once; a second run is refused and changes nothing.
func TestInitDeployment(t *testing.T) {
	k := natsauth.DirKeys(t.TempDir())
	d, err := InitDeployment(k, "axiom", "/var/lib/nats/resolver")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"operator.nk", "trust.conf", "serve.creds", "sys.creds", "enroll.creds", "accounts.json"} {
		if _, err := k.Get(name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := InitDeployment(k, "axiom", "/x"); !errors.Is(err, ErrDeploymentExists) {
		t.Fatalf("a second init: %v", err)
	}
	again, err := natsauth.Load(k)
	if err != nil || again.Operator.JWT != d.Operator.JWT {
		t.Fatalf("the deployment changed (%v)", err)
	}
}
