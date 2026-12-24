// Command axiomd is the control plane's daemon (forge 20c-1): on a host
// (axiomd host) or inside an instance (axiomd agent) it enrolls once, then
// reconciles its target's desired state, serves its control requests and
// reports facts and heartbeats. Build it with scripts/build.sh -o out/axiomd.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/agent"
	"github.com/SgtFlame/foundation/backend/features/controlplane/collect"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/daemon"
	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
	"github.com/SgtFlame/foundation/backend/features/controlplane/gate"
	"github.com/SgtFlame/foundation/backend/features/controlplane/hostd"
	"github.com/SgtFlame/foundation/backend/features/controlplane/packages"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ship"
	"github.com/SgtFlame/foundation/backend/features/controlplane/watch"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats.go"
)

const defaultConfig = "/etc/axiomd/axiomd.json"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "enroll":
		err = enroll(os.Args[2:])
	case "host", "agent":
		err = run(os.Args[1], os.Args[2:])
	case "gate":
		err = serveGate(os.Args[2:])
	case "mail":
		err = serveMail(os.Args[2:])
	case "forward":
		err = forwards(os.Args[2:])
	case "repo-serve":
		err = repoServe(os.Args[2:])
	case "unit-credentials":
		if len(os.Args) != 3 {
			usage()
			os.Exit(2)
		}
		err = agent.AskLocal("", os.Args[2]) // forge 20d-2: run by axiom-serve-creds@<unit>
	case "notice":
		err = notice(os.Args[2:])
	case "version":
		fmt.Println(daemon.Version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "axiomd:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  axiomd enroll --token <t> --url <nats urls> [--enroll-creds f] [--ca f] [--mode host|agent] [--config f] [--state dir]
  axiomd enroll --from /etc/axiomd/enroll.json [--config f] [--state dir]
  axiomd host [--config f] [--lxd-socket path] [--watch f]
  axiomd agent [--config f]
  axiomd unit-credentials <unit>
  axiomd notice --reason backup|deploy|upgrade [--in 5m] [--for 1m] [--message text] [--config f]
  axiomd notice --clear [--config f]
  axiomd forward [--state dir] [--socket path]
  axiomd repo-serve [--config f] [--listen addr]
  axiomd gate [--nats-url url] [--creds f] [--nats-ca f] [--logs url] [--metrics url]
  axiomd mail --host <name> --cert f --key f [--nats-url url] [--creds f] [--nats-ca f] [--services list] [--proxy-from cidrs] [--blocklist zone]
  axiomd version`)
}

func enroll(args []string) error {
	fs := flag.NewFlagSet("enroll", flag.ExitOnError)
	token := fs.String("token", "", "the one-time enrollment token")
	urls := fs.String("url", "", "the NATS URLs, comma separated")
	creds := fs.String("enroll-creds", "", "the shared enroll user's creds file")
	ca := fs.String("ca", "", "the deployment's CA certificate")
	mode := fs.String("mode", "host", "host or agent")
	config := fs.String("config", defaultConfig, "where the config is written")
	state := fs.String("state", "/var/lib/axiomd", "the daemon's state directory (the creds file is kept here)")
	from := fs.String("from", "", "an enrollment file a host wrote (cloud-init), in place of the other flags")
	_ = fs.Parse(args)
	if *from != "" {
		c, err := daemon.EnrollFrom(context.Background(), *from, *state, *config)
		if err != nil {
			return err
		}
		_ = os.Remove(*from) // its token is spent
		fmt.Printf("enrolled as %s; config written to %s\n", c.Target, *config)
		return nil
	}
	if *token == "" || *urls == "" {
		return fmt.Errorf("--token and --url are required")
	}
	c := daemon.Config{Mode: *mode, NatsURLs: strings.Split(*urls, ","), CA: *ca, State: *state}
	c, err := daemon.Enroll(context.Background(), c, *creds, *token, *config)
	if err != nil {
		return err
	}
	fmt.Printf("enrolled as %s; config written to %s\n", c.Target, *config)
	return nil
}

func run(mode string, args []string) error {
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	config := fs.String("config", defaultConfig, "the config file")
	socket := fs.String("lxd-socket", "", "LXD's socket (host mode; found when left out)")
	watched := fs.String("watch", "/etc/axiomd/watch.json", "what a host mails about when it is down (host mode; none when there is no such file)")
	_ = fs.Parse(args)
	c, err := daemon.LoadConfig(*config)
	if err != nil {
		return err
	}
	if c.Mode != "" && c.Mode != mode {
		return fmt.Errorf("the config is for %s mode", c.Mode)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if mode == "host" {
		d, h, err := hostd.New(c, *socket) // forge 20c-2: LXD instances
		if err != nil {
			return err
		}
		w, err := watcher(c, h, *watched) // forge 72d-2
		if err != nil {
			return err
		}
		go h.Forwards.Run(ctx) // forge 23g-2
		m := &collect.Machine{Host: true, Containers: h.LXD.Metrics}
		figures := m.Collect
		if w != nil {
			go w.Run(ctx)
			figures = func(ctx context.Context, b *metrics.Batch) { m.Collect(ctx, b); w.Collect(b) }
		}
		// The watcher goes on while NATS is away, so not reaching it is no
		// reason to end.
		return insist(ctx, func() error {
			ctx, stop := context.WithCancel(ctx)
			wait, err := monitor(ctx, c, figures)
			if err != nil {
				stop()
				return err
			}
			defer func() { stop(); wait() }()
			return d.Run(ctx)
		})
	}
	d, a := agent.New(c)                          // forge 20d-1: packages, files, units, health
	if err := a.ServeLocal(ctx, ""); err != nil { // forge 20d-2: serve units' credentials
		return err
	}
	wait, err := monitor(ctx, c, (&collect.Machine{Health: a.Health}).Collect)
	if err != nil {
		return err
	}
	defer func() { stop(); wait() }()
	return d.Run(ctx)
}

// watcher is the host's own (forge 72d-2), nil without a config file.
func watcher(c daemon.Config, h *hostd.Host, config string) (*watch.Watcher, error) {
	conf, err := watch.LoadConfig(config)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h.Watch = &watch.Watcher{Config: conf, File: filepath.Join(c.State, "watch.json"), Running: func(ctx context.Context, name string) (bool, error) {
		i, err := h.LXD.Instance(ctx, name)
		return i.Running(), err
	}}
	return h.Watch, nil
}

// insist runs work again a while after it fails, until ctx ends.
func insist(ctx context.Context, work func() error) error {
	for {
		err := work()
		if ctx.Err() != nil {
			return nil
		}
		fmt.Fprintln(os.Stderr, "axiomd: trying again in 5 seconds:", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}

// monitor sends the machine's journal (forge 72a-1) and figures (forge
// 72a-2) to the monitoring gate until ctx ends, on a connection of their
// own, as far as the config asks for them. wait returns once what could
// not be sent is on disk.
func monitor(ctx context.Context, c daemon.Config, figures func(context.Context, *metrics.Batch)) (wait func(), err error) {
	if !c.ShipLogs && !c.ShipMetrics {
		return func() {}, nil
	}
	d := &daemon.Daemon{Config: c}
	if err := d.Connect(nil); err != nil {
		return nil, err
	}
	t, _ := c.TargetOf()
	put := func(what string) func(context.Context, []byte) (int, string, error) {
		return func(ctx context.Context, zipped []byte) (int, string, error) {
			return gate.Put(ctx, d.Control().NC, t, what, zipped)
		}
	}
	if c.ShipLogs {
		go (&ship.Shipper{State: c.State, Send: put(ctl.MonitorLogs)}).Run(ctx)
	}
	var wg sync.WaitGroup
	if c.ShipMetrics {
		p := &metrics.Pusher{Dir: filepath.Join(c.State, "metrics"), Send: put(ctl.MonitorMetrics), Collect: figures}
		wg.Go(func() { p.Run(ctx) })
	}
	return wg.Wait, nil
}

// serveGate is the only way into the log and metric databases on this
// machine (forge 72a-1), over NATS as a user of its own (gate.Permissions).
func serveGate(args []string) error {
	fs := flag.NewFlagSet("gate", flag.ExitOnError)
	natsURL := fs.String("nats-url", os.Getenv("NATS_URL"), "the deployment's NATS (default $NATS_URL)")
	creds := fs.String("creds", "/etc/axiomd/gate.creds", "the gate's own user")
	ca := fs.String("nats-ca", "", "the deployment's CA certificate")
	logs := fs.String("logs", "http://127.0.0.1:9428", "VictoriaLogs")
	metrics := fs.String("metrics", "http://127.0.0.1:8428", "VictoriaMetrics")
	_ = fs.Parse(args)
	if *natsURL == "" {
		return fmt.Errorf("--nats-url is needed")
	}
	g := &gate.Gate{}
	for _, x := range []struct {
		raw string
		to  **url.URL
	}{{*logs, &g.Logs}, {*metrics, &g.Metrics}} {
		if x.raw == "" {
			continue
		}
		u, err := url.Parse(x.raw)
		if err != nil || u.Host == "" {
			return fmt.Errorf("%q is not a URL", x.raw)
		}
		*x.to = u
	}
	opts := []nats.Option{nats.Name("axiomd-gate"), nats.UserCredentials(*creds), nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1), nats.ReconnectWait(2 * time.Second), nats.IgnoreAuthErrorAbort()}
	if *ca != "" {
		opts = append(opts, nats.RootCAs(*ca))
	}
	nc, err := nats.Connect(*natsURL, opts...)
	if err != nil {
		return err
	}
	defer nc.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return g.Serve(ctx, nc)
}

// forwards passes the host's ports on to its containers (forge 23g-1), as
// the table says that the host daemon hands over on the socket. It starts
// with the last one, so it needs neither the daemon nor NATS.
func forwards(args []string) error {
	fs := flag.NewFlagSet("forward", flag.ExitOnError)
	state := fs.String("state", "/var/lib/axiomd-forward", "where the last table is kept")
	socket := fs.String("socket", forward.Socket, "where the host daemon hands over the table")
	_ = fs.Parse(args)
	f := &forward.Forwarder{File: filepath.Join(*state, "forwards.json")}
	if err := f.Start(); err != nil {
		// The daemon hands it a whole one soon
		fmt.Fprintln(os.Stderr, "axiomd:", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go f.Run(ctx)
	defer f.Close()
	return f.Serve(ctx, *socket)
}

// repoServe serves the first-party apt repository from the control
// account's object store over HTTP (forge 20f-1), with the daemon's own
// credentials; the agent runs it on every NATS node's instance.
func repoServe(args []string) error {
	fs := flag.NewFlagSet("repo-serve", flag.ExitOnError)
	config := fs.String("config", defaultConfig, "the config file")
	listen := fs.String("listen", ":"+strconv.Itoa(ctl.RepoPort), "the address to serve on")
	_ = fs.Parse(args)
	c, err := daemon.LoadConfig(*config)
	if err != nil {
		return err
	}
	d := &daemon.Daemon{Config: c}
	if err := d.Connect(nil); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: *listen, Handler: &packages.Server{JS: d.Control().JS}, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// notice tells everyone with Axiom open of a planned pause (forge 23d-7b),
// or with --clear that it is over; only a host's daemon may. It prints when
// the pause starts, in Unix seconds, for the script that waits for it.
func notice(args []string) error {
	fs := flag.NewFlagSet("notice", flag.ExitOnError)
	config := fs.String("config", defaultConfig, "the config file")
	reason := fs.String("reason", "", "why: backup, deploy or upgrade")
	in := fs.Duration("in", 5*time.Minute, "how long until the pause")
	lasts := fs.Duration("for", time.Minute, "how long the pause is expected to last")
	message := fs.String("message", "", "a sentence shown with it")
	over := fs.Bool("clear", false, "the pause is over, or called off")
	_ = fs.Parse(args)
	c, err := daemon.LoadConfig(*config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if *over {
		return daemon.ClearNotice(ctx, c)
	}
	n := maintenance.Notice{Reason: *reason, StartsAt: time.Now().Add(*in).UTC().Truncate(time.Second), ExpectedSeconds: int(lasts.Seconds()), Message: *message}
	if err := daemon.Notify(ctx, c, n); err != nil {
		return err
	}
	fmt.Println(n.StartsAt.Unix())
	return nil
}
