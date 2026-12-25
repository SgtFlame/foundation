package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
)

// ConnectArgs name a provider account's connection in the root tenant
// (forge 23d-1): its connector type, its name (what makes it the same
// connection on a second run), its settings and its secrets.
type ConnectArgs struct {
	Type     string            `json:"type"`
	Name     string            `json:"name"`
	Settings map[string]any    `json:"settings,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
	// NoSecrets makes a connection without secrets, for a type that takes
	// none (infratest); otherwise making one needs its secrets.
	NoSecrets bool `json:"noSecrets,omitempty"`
}

// ConnectResult is the connection's id and what Connect did to it.
type ConnectResult struct {
	ID      string `json:"id"`
	Created bool   `json:"created,omitempty"`
	Updated bool   `json:"updated,omitempty"`
}

// connectionView is what connections.list gives of a connection.
type connectionView struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Owner    string         `json:"owner"`
	Settings map[string]any `json:"settings"`
	Status   string         `json:"status"`
}

// FindConnection signs in, switches to the root tenant and gives the id of
// the tenant connection of this type and name ("" when there is none).
func FindConnection(ctx context.Context, c *liveclient.Client, typ, name string) (string, error) {
	v, err := findConnection(ctx, c, typ, name)
	if err != nil || v == nil {
		return "", err
	}
	return v.ID, nil
}

func rootTenant(ctx context.Context, c *liveclient.Client) error {
	if err := c.SignIn(ctx); err != nil {
		return err
	}
	if _, err := c.Post(ctx, "/identity/switch-tenant", map[string]string{"tenantId": strconv.FormatUint(features.RootTenantID, 10)}); err != nil {
		return fmt.Errorf("switching to the root tenant: %w", err)
	}
	return nil
}

func findConnection(ctx context.Context, c *liveclient.Client, typ, name string) (*connectionView, error) {
	if err := rootTenant(ctx, c); err != nil {
		return nil, err
	}
	params, _ := json.Marshal(map[string]string{"type": typ})
	raw, err := c.Snapshot(ctx, "connections.list", params)
	if err != nil {
		return nil, err
	}
	var list struct {
		Connections []connectionView `json:"connections"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("reading connections.list: %w", err)
	}
	for i, v := range list.Connections {
		if v.Type == typ && v.Name == name && v.Owner == "tenant" {
			return &list.Connections[i], nil
		}
	}
	return nil, nil
}

// Connect makes or updates the root tenant's connection to a provider
// account, as the bootstrap does with the service principal it made
// (forge 23d-1). A connection of the type and name that exists is updated
// only when a setting differs or secrets are given, and enabled again when
// it failed to sign in and nothing differs; one that does not exist is
// created, owned by the tenant, and needs its secrets. Secrets travel only
// in the command, which the server seals before anything stores it.
func Connect(ctx context.Context, c *liveclient.Client, a ConnectArgs) (ConnectResult, error) {
	if a.Type == "" || a.Name == "" {
		return ConnectResult{}, fmt.Errorf("a connection needs a type and a name")
	}
	v, err := findConnection(ctx, c, a.Type, a.Name)
	if err != nil {
		return ConnectResult{}, err
	}
	send := func(cmd, target string, args any) (liveclient.Reply, error) {
		raw, _ := json.Marshal(args)
		r, err := c.Send(ctx, liveclient.Command{ID: c.NewID("connect"), Command: cmd, Target: target, Args: raw, Actor: "bootstrap"})
		if err != nil {
			return r, err
		}
		if !r.OK {
			return r, fmt.Errorf("%s refused: %s (%s) %s", cmd, r.Message, r.ErrorCode, string(r.Problems))
		}
		return r, nil
	}
	if v == nil {
		if len(a.Secrets) == 0 && !a.NoSecrets {
			return ConnectResult{}, fmt.Errorf("there is no %s connection %q yet, and making one needs its secrets", a.Type, a.Name)
		}
		create := map[string]any{"type": a.Type, "name": a.Name, "owner": "tenant", "settings": a.Settings}
		if len(a.Secrets) > 0 {
			create["secrets"] = a.Secrets
		}
		r, err := send("connection.create", "", create)
		if err != nil {
			return ConnectResult{}, err
		}
		return ConnectResult{ID: r.Target, Created: true}, nil
	}
	changed := map[string]any{}
	for k, want := range a.Settings {
		if have, ok := v.Settings[k]; !ok || !sameJSON(have, want) {
			changed[k] = want
		}
	}
	if len(changed) == 0 && len(a.Secrets) == 0 {
		if v.Status == "error" { // nothing to change, but no call reaches it until it is tried again (forge 099-048)
			if _, err := send("connection.enable", v.ID, map[string]any{}); err != nil {
				return ConnectResult{}, err
			}
			return ConnectResult{ID: v.ID, Updated: true}, nil
		}
		return ConnectResult{ID: v.ID}, nil
	}
	args := map[string]any{}
	if len(changed) > 0 {
		args["settings"] = changed
	}
	if len(a.Secrets) > 0 {
		args["secrets"] = a.Secrets
	}
	if _, err := send("connection.update", v.ID, args); err != nil {
		return ConnectResult{}, err
	}
	return ConnectResult{ID: v.ID, Updated: true}, nil
}

// sameJSON compares two values as JSON gives them (numbers as float64).
func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	var p, q any
	_ = json.Unmarshal(x, &p)
	_ = json.Unmarshal(y, &q)
	return reflect.DeepEqual(p, q)
}
