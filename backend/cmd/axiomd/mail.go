package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailfront"
	"github.com/SgtFlame/foundation/backend/features/mailfront/wire"
	"github.com/nats-io/nats.go"
)

// serveMail is the mail server that faces the internet (forge 23h), over
// NATS as a user of its own (wire.Permissions). Every flag may be given in
// the environment instead, as the unit's mail.env does.
func serveMail(args []string) error {
	env := func(name, def string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return def
	}
	fs := flag.NewFlagSet("mail", flag.ExitOnError)
	natsURL := fs.String("nats-url", os.Getenv("NATS_URL"), "the deployment's NATS (default $NATS_URL)")
	creds := fs.String("creds", env("MAIL_CREDS", "/etc/axiomd/mail.creds"), "the mail server's own user")
	ca := fs.String("nats-ca", os.Getenv("NATS_CA"), "the deployment's CA certificate")
	host := fs.String("host", os.Getenv("MAIL_HOST"), "its name, such as mail.example.com, which the certificate is for ($MAIL_HOST)")
	cert := fs.String("cert", env("MAIL_CERT", "/run/axiomd-mail/fullchain.pem"), "its certificate, read again when it changes")
	key := fs.String("key", env("MAIL_KEY", "/run/axiomd-mail/privkey.pem"), "the certificate's key")
	services := fs.String("services", env("MAIL_SERVICES", "smtp,submission,submissions,imaps,pop3s"), "what it offers; name=port for another port")
	listen := fs.String("listen", os.Getenv("MAIL_LISTEN"), "the address it listens on (default every one)")
	proxies := fs.String("proxy-from", os.Getenv("MAIL_PROXY_FROM"), "who forwards the ports and says whom for, as addresses or CIDRs ($MAIL_PROXY_FROM)")
	blocklist := fs.String("blocklist", os.Getenv("MAIL_BLOCKLIST"), "a DNS blocklist whose addresses' mail goes to Junk (default none)")
	_ = fs.Parse(args)
	if *natsURL == "" || *host == "" {
		return fmt.Errorf("--nats-url and --host are needed")
	}
	o := mailfront.Options{Host: *host, Blocklist: *blocklist}
	for _, p := range strings.FieldsFunc(*proxies, func(r rune) bool { return r == ',' || r == ' ' }) {
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			a, aerr := netip.ParseAddr(p)
			if aerr != nil {
				return fmt.Errorf("--proxy-from: %q is no address", p)
			}
			prefix = netip.PrefixFrom(a, a.BitLen())
		}
		o.ProxyFrom = append(o.ProxyFrom, prefix)
	}
	var err error
	if o.TLS, err = mailfront.Certificate(*cert, *key); err != nil {
		return fmt.Errorf("the certificate: %w", err)
	}
	opts := []nats.Option{nats.Name("axiomd-mail"), nats.UserCredentials(*creds), nats.CustomInboxPrefix(wire.InboxPrefix),
		nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1), nats.ReconnectWait(2 * time.Second), nats.IgnoreAuthErrorAbort()}
	if *ca != "" {
		opts = append(opts, nats.RootCAs(*ca))
	}
	nc, err := nats.Connect(*natsURL, opts...)
	if err != nil {
		return err
	}
	defer nc.Close()
	o.Axiom = wire.Client{NC: nc}
	s := mailfront.New(o)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	type opened struct {
		name string
		l    net.Listener
	}
	var all []opened
	for _, x := range strings.Split(*services, ",") {
		name, at, given := strings.Cut(strings.TrimSpace(x), "=")
		port, ok := mailfront.Ports[name]
		if !ok {
			return fmt.Errorf("--services: there is no %q", name)
		}
		if given {
			if port, err = strconv.Atoi(at); err != nil {
				return fmt.Errorf("--services: %q is no port", at)
			}
		}
		l, err := net.Listen("tcp", net.JoinHostPort(*listen, strconv.Itoa(port)))
		if err != nil {
			return err
		}
		defer l.Close()
		all = append(all, opened{name, l})
	}
	ended := make(chan error, len(all))
	for _, x := range all {
		go func() {
			err := s.Serve(ctx, x.name, x.l)
			if err != nil {
				err = fmt.Errorf("%s: %w", x.name, err)
			}
			stop() // one that ends takes the rest with it, and systemd starts them again
			ended <- err
		}()
	}
	var failed error
	for range all {
		failed = errors.Join(failed, <-ended)
	}
	return failed
}
