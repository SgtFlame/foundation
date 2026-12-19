package natsauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/secrets/vault"
)

// VaultPrefix marks a deployment's keys kept in Vault rather than a
// directory (forge 23e-3a): `vault:<path>`, such as `vault:nats`, is the
// folder <path> of the KV mount UseVault named, so no seed is written to a
// disk. serve's --nats-keys and the CLI's --keys take it wherever they take
// a directory.
const VaultPrefix = "vault:"

var vaultKV struct {
	sync.Mutex
	kv  vault.KV
	set bool
}

// UseVault is the KV mount `vault:` keys live in: serve calls it once it
// is unsealed, with its own token's mount. Without it (the CLI) OpenKeys
// takes VAULT_ADDR, VAULT_TOKEN and FOUNDATION_VAULT_MOUNT (default
// foundation) from the environment.
func UseVault(kv vault.KV) {
	vaultKV.Lock()
	defer vaultKV.Unlock()
	vaultKV.kv, vaultKV.set = kv, true
}

// VaultKeys keeps each value as the field `value` of the secret
// <Path>/<name> in a KV v2 mount. A missing one is os.ErrNotExist, as with
// DirKeys, so Load treats an offline operator seed the same way.
type VaultKeys struct {
	KV   vault.KV
	Path string
}

const vaultTimeout = 10 * time.Second

func (v VaultKeys) path(name string) string {
	return strings.Trim(v.Path, "/") + "/" + name
}

func (v VaultKeys) Get(name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()
	s, err := v.KV.Get(ctx, v.path(name))
	if errors.Is(err, vault.ErrNotFound) {
		return nil, fmt.Errorf("%s: %w", name, os.ErrNotExist)
	}
	if err != nil {
		return nil, log.Wrapf(err, "read %s from Vault", name)
	}
	value, ok := s.Data["value"].(string)
	if !ok {
		return nil, log.Code("bad_key").Errorf("%s in Vault has no value", name)
	}
	return []byte(value), nil
}

func (v VaultKeys) Put(name string, value []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()
	_, err := v.KV.Put(ctx, v.path(name), map[string]any{"value": string(value)})
	return log.Wrapf(err, "write %s to Vault", name)
}

// OpenKeys is where spec keeps a deployment's keys: nil for "", VaultKeys
// for `vault:<path>` (after UseVault), else the directory DirKeys.
func OpenKeys(spec string) (Keys, error) {
	switch {
	case spec == "":
		return nil, nil
	case strings.HasPrefix(spec, VaultPrefix):
		path := strings.Trim(strings.TrimPrefix(spec, VaultPrefix), "/")
		if path == "" {
			return nil, log.Code("bad_keys").Errorf("%s names no folder, e.g. vault:nats", spec)
		}
		vaultKV.Lock()
		kv, set := vaultKV.kv, vaultKV.set
		vaultKV.Unlock()
		if !set {
			// the CLI: the operator's Vault from the environment, its
			// token never on a command line
			addr, token := os.Getenv("VAULT_ADDR"), os.Getenv("VAULT_TOKEN")
			if addr == "" || token == "" {
				return nil, log.Code("no_vault").Errorf("the NATS keys are in Vault (%s): set VAULT_ADDR and VAULT_TOKEN", spec)
			}
			c, err := vault.New(addr, token)
			if err != nil {
				return nil, log.Wrap(err)
			}
			mount := os.Getenv("FOUNDATION_VAULT_MOUNT")
			if mount == "" {
				mount = "foundation"
			}
			kv = c.KV(mount)
		}
		return VaultKeys{KV: kv, Path: path}, nil
	default:
		return DirKeys(spec), nil
	}
}

// InVault tells whether spec keeps the keys in Vault.
func InVault(spec string) bool { return strings.HasPrefix(spec, VaultPrefix) }
