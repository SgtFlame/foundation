package ctl

import (
	"errors"
	"os"

	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
)

// ErrDeploymentExists is InitDeployment refusing keys that hold one.
var ErrDeploymentExists = errors.New("the keys already hold a deployment")

// InitDeployment makes a new deployment's NATS trust chain in k (forge
// 20a-2; shared by `cli nats init` and forge's `nats-init` since 23e-3a):
// the operator and its SYS, CTL and APP accounts, trust.conf (the lines
// every nats-server.conf includes, its resolver in resolverDir), and three
// creds: serve.creds (an APP user), sys.creds (a SYS user that pushes
// accounts) and enroll.creds (the CTL user every axiomd enrolls with). It
// refuses keys that already hold a deployment.
func InitDeployment(k natsauth.Keys, name, resolverDir string) (*natsauth.Deployment, error) {
	if _, err := k.Get("operator.jwt"); err == nil {
		return nil, ErrDeploymentExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	d, err := natsauth.Init(name)
	if err != nil {
		return nil, err
	}
	if err := d.Save(k); err != nil {
		return nil, err
	}
	if err := k.Put("trust.conf", []byte(d.ServerConfig(resolverDir))); err != nil {
		return nil, err
	}
	for _, u := range []struct{ account, name string }{{natsauth.App, "serve"}, {natsauth.System, "sys"}} {
		user, err := d.Account(u.account).NewUser(u.name, natsauth.Everything, 0)
		if err != nil {
			return nil, err
		}
		if err := k.Put(u.name+".creds", user.Creds); err != nil {
			return nil, err
		}
	}
	enroll, err := d.Account(natsauth.Control).NewUser("enroll", EnrollPermissions, 0)
	if err != nil {
		return nil, err
	}
	return d, k.Put("enroll.creds", enroll.Creds)
}
