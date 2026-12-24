package mailfront

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailfront/wire"
	"github.com/emersion/go-msgauth/authres"
	"github.com/emersion/go-smtp"
)

// mostHops is how many servers a message may have gone through: more is a
// loop.
const mostHops = 50

// receiving is a connection on port 25: another mail server's.
type receiving struct {
	s       *Server
	ctx     context.Context
	c       *smtp.Conn
	ip      netip.Addr
	from    string
	to      []string
	unknown int
}

func (s *Server) receive(ctx context.Context, c *smtp.Conn) smtp.Session {
	return &receiving{s: s, ctx: ctx, c: c, ip: ip(c.Conn())}
}

func smtpError(code int, enhanced smtp.EnhancedCode, format string, a ...any) error {
	return &smtp.SMTPError{Code: code, EnhancedCode: enhanced, Message: oneLine(fmt.Sprintf(format, a...))}
}

// asSMTP says Axiom's no as SMTP does: later, or never.
func asSMTP(err error) error {
	switch wire.Code(err) {
	case wire.Unknown:
		return smtpError(550, smtp.EnhancedCode{5, 1, 1}, "%s", err)
	case wire.Full:
		return smtpError(452, smtp.EnhancedCode{4, 2, 2}, "%s", err)
	case wire.Denied:
		return smtpError(535, smtp.EnhancedCode{5, 7, 8}, "%s", err)
	case wire.Locked:
		return smtpError(454, smtp.EnhancedCode{4, 7, 0}, "%s", err)
	case wire.Refused:
		return smtpError(554, smtp.EnhancedCode{5, 7, 1}, "%s", err)
	}
	return smtpError(451, smtp.EnhancedCode{4, 3, 0}, "%s", err)
}

func (r *receiving) Reset()        { r.from, r.to = "", nil }
func (r *receiving) Logout() error { return nil }

func (r *receiving) Mail(from string, _ *smtp.MailOptions) error {
	if !r.s.guard.mail(r.ip) {
		return smtpError(450, smtp.EnhancedCode{4, 7, 1}, "too many messages: try again later")
	}
	r.from = from
	return nil
}

func (r *receiving) Rcpt(to string, _ *smtp.RcptOptions) error {
	if r.unknown >= r.s.o.Limits.Unknown {
		return smtpError(421, smtp.EnhancedCode{4, 7, 0}, "too many addresses that are not here")
	}
	if err := r.s.o.Axiom.Recipient(r.ctx, to); err != nil {
		if wire.Code(err) == wire.Unknown {
			r.unknown++
		}
		return asSMTP(err)
	}
	r.to = append(r.to, to)
	return nil
}

func (r *receiving) Data(body io.Reader) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		if errors.Is(err, smtp.ErrDataTooLarge) {
			return err
		}
		return smtpError(451, smtp.EnhancedCode{4, 3, 0}, "the message was cut off")
	}
	key := sha256.Sum256(append([]byte(r.from+"\n"), raw...))
	host := r.s.o.Host
	raw, hops := cleaned(raw, host)
	if hops > mostHops {
		return smtpError(554, smtp.EnhancedCode{5, 4, 6}, "this message goes round in circles")
	}
	helo := plainName(strings.ToLower(r.c.Hostname()))
	v := r.s.check(r.ctx, r.ip, helo, r.from, raw)
	if v.junk == "" && r.s.listed(r.ctx, r.ip) {
		v.junk = "its server is on " + r.s.o.Blocklist
	}

	var head bytes.Buffer
	fmt.Fprintf(&head, "Return-Path: <%s>\r\n", plainName(r.from))
	fmt.Fprintf(&head, "Authentication-Results: %s\r\n", strings.ReplaceAll(oneLine(authres.Format(host, v.results)), "; ", ";\r\n\t"))
	if v.junk != "" {
		fmt.Fprintf(&head, "X-Axiom-Junk: %s\r\n", v.junk)
	}
	with := "ESMTP"
	if _, ok := r.c.TLSConnectionState(); ok {
		with = "ESMTPS"
	}
	fmt.Fprintf(&head, "Received: from %s ([%s])\r\n\tby %s with %s id %s;\r\n\t%s\r\n", helo, r.ip, host, with, hex.EncodeToString(key[:8]), time.Now().UTC().Format(time.RFC1123Z))

	ctx, done := context.WithTimeout(r.ctx, 5*time.Minute)
	defer done()
	err = r.s.o.Axiom.Deliver(ctx, wire.Envelope{From: r.from, To: r.to, Key: hex.EncodeToString(key[:]), Junk: v.junk != ""}, append(head.Bytes(), raw...))
	if err != nil {
		log.Info(r.ctx, "a message from %s was not taken: %s", r.ip, wire.Code(err))
		return asSMTP(err)
	}
	return nil
}
