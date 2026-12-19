package ctl

import (
	"os"
	"path/filepath"
	"testing"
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
