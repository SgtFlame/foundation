package watch

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// Mail is the mail server the host sends with by itself. It is read anew
// for every message, so a changed password needs no restart.
type Mail struct {
	Host     string `json:"host"`
	Port     int    `json:"port"` // 465 is TLS from the start, others STARTTLS
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`

	roots *x509.CertPool // for tests
}

func readMail(path string) (Mail, error) {
	var m Mail
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return m, fmt.Errorf("no mail server is set up on this host yet")
	}
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Host == "" || m.Port == 0 {
		return m, fmt.Errorf("the mail server's settings cannot be read")
	}
	return m, nil
}

// message is one mail's text, as it goes over the wire.
func message(from, to *mail.Address, subject, body string, at time.Time) []byte {
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	_, domain, _ := strings.Cut(from.Address, "@")
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", from.String()}, {"To", to.String()}, {"Subject", mime.QEncoding.Encode("utf-8", oneLine(subject))},
		{"Date", at.Format(time.RFC1123Z)}, {"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"}, {"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b)
	_, _ = q.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = q.Close()
	return b.Bytes()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Send mails one person. Nothing is sent, the password least of all, over
// a connection without TLS, but to this machine itself.
func (m Mail) Send(ctx context.Context, to, subject, body string, at time.Time) error {
	f, err := mail.ParseAddress(m.From)
	if err != nil {
		return fmt.Errorf("the sender's address is not one")
	}
	t, err := mail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("%q is not an email address", to)
	}
	addr := net.JoinHostPort(m.Host, fmt.Sprint(m.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("the mail server %s does not answer", addr)
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	conf := &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12, RootCAs: m.roots}
	if m.Port == 465 {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return fmt.Errorf("the mail server %s: %w", addr, err)
	}
	defer c.Close()
	if _, secure := conn.(*tls.Conn); !secure {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(conf); err != nil {
				return fmt.Errorf("the mail server %s: %w", addr, err)
			}
		} else if ip := net.ParseIP(m.Host); ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("the mail server %s offers no TLS", addr)
		}
	}
	if m.Username != "" {
		_, how := c.Extension("AUTH")
		var a smtp.Auth = smtp.PlainAuth("", m.Username, m.Password, m.Host)
		if ways := strings.Fields(strings.ToUpper(how)); !has(ways, "PLAIN") && has(ways, "LOGIN") {
			a = &login{user: m.Username, password: m.Password}
		}
		if err := c.Auth(a); err != nil {
			return fmt.Errorf("the mail server %s refuses the user name or password", addr)
		}
	}
	if err := c.Mail(f.Address); err != nil {
		return fmt.Errorf("the mail server refuses the sender: %w", err)
	}
	if err := c.Rcpt(t.Address); err != nil {
		return fmt.Errorf("the mail server refuses the address: %w", err)
	}
	w, err := c.Data()
	if err == nil {
		if _, err = w.Write(message(f, t, subject, body, at)); err == nil {
			err = w.Close()
		}
	}
	if err != nil {
		return fmt.Errorf("the mail server refuses the message: %w", err)
	}
	_ = c.Quit() // it is accepted already
	return nil
}

func has(all []string, one string) bool {
	for _, s := range all {
		if s == one {
			return true
		}
	}
	return false
}

// login is AUTH LOGIN, all that some servers offer.
type login struct{ user, password string }

func (l *login) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("no TLS")
	}
	return "LOGIN", nil, nil
}

func (l *login) Next(ask []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(string(ask)), "user") {
		return []byte(l.user), nil
	}
	return []byte(l.password), nil
}
