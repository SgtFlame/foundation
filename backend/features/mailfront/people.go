package mailfront

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailfront/wire"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

const (
	longestLine  = 8 << 10
	imapIdle     = 35 * time.Minute // RFC 3501 asks for 30
	pop3Idle     = 10 * time.Minute
	wrongTries   = 3 // of a password, a connection
	signInWithin = time.Minute
)

// submitting is a person's mail program that sends.
type submitting struct {
	s     *Server
	ctx   context.Context
	c     *smtp.Conn
	axiom net.Conn
	from  string
	to    []string
	wrong int
}

func (s *Server) submission(ctx context.Context, c *smtp.Conn) smtp.Session {
	return &submitting{s: s, ctx: ctx, c: c}
}

func (p *submitting) AuthMechanisms() []string { return []string{sasl.Plain, sasl.Login} }

func (p *submitting) Auth(mech string) (sasl.Server, error) {
	check := func(name, password string) error {
		if p.axiom != nil {
			return smtpError(503, smtp.EnhancedCode{5, 5, 1}, "signed in already")
		}
		if p.wrong >= wrongTries {
			return smtpError(421, smtp.EnhancedCode{4, 7, 0}, "too many wrong passwords")
		}
		conn, err := p.s.o.Axiom.Open(p.ctx, wire.Opening{Kind: wire.Submit, Name: name, Password: password, IP: ip(p.c.Conn()).String()})
		if err != nil {
			p.wrong++
			return asSMTP(err)
		}
		p.axiom = conn
		return nil
	}
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(_, name, password string) error { return check(name, password) }), nil
	case sasl.Login:
		return &login{check: check}, nil
	}
	return nil, smtp.ErrAuthUnknownMechanism
}

// login is the LOGIN mechanism, which Outlook still speaks.
type login struct {
	check func(name, password string) error
	step  int
	name  string
}

func (l *login) Next(response []byte) ([]byte, bool, error) {
	if l.step == 0 && response == nil {
		l.step = 1
		return []byte("Username:"), false, nil
	}
	if l.step < 2 {
		l.name, l.step = string(response), 2
		return []byte("Password:"), false, nil
	}
	return nil, true, l.check(l.name, string(response))
}

func (p *submitting) Reset() { p.from, p.to = "", nil }

func (p *submitting) Logout() error {
	if p.axiom != nil {
		return p.axiom.Close()
	}
	return nil
}

func (p *submitting) Mail(from string, _ *smtp.MailOptions) error {
	if p.axiom == nil {
		return smtpError(530, smtp.EnhancedCode{5, 7, 0}, "sign in first")
	}
	p.from = from
	return nil
}

func (p *submitting) Rcpt(to string, _ *smtp.RcptOptions) error {
	if _, d, ok := cutLast(to); !ok || !strings.Contains(d, ".") {
		return smtpError(553, smtp.EnhancedCode{5, 1, 3}, "%q is no address", to)
	}
	p.to = append(p.to, to)
	return nil
}

func (p *submitting) Data(body io.Reader) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		if errors.Is(err, smtp.ErrDataTooLarge) {
			return err
		}
		return smtpError(451, smtp.EnhancedCode{4, 3, 0}, "the message was cut off")
	}
	if err := wire.Send(p.axiom, wire.Envelope{From: p.from, To: p.to}, raw); err != nil {
		return asSMTP(err)
	}
	return nil
}

// imap answers what comes before the sign-in, and then joins the program to
// Axiom's own IMAP server.
func (s *Server) imap(ctx context.Context, c net.Conn) {
	r := bufio.NewReaderSize(c, longestLine)
	say := func(format string, a ...any) bool {
		_ = c.SetWriteDeadline(time.Now().Add(time.Minute))
		_, err := fmt.Fprintf(c, format+"\r\n", a...)
		return err == nil
	}
	const capabilities = "IMAP4rev1 SASL-IR LITERAL+ ID AUTH=PLAIN"
	_ = c.SetReadDeadline(time.Now().Add(signInWithin))
	if !say("* OK [CAPABILITY %s] Axiom mail", capabilities) {
		return
	}
	for wrong := 0; ; {
		args, err := imapLine(r, say)
		if err != nil {
			if errors.Is(err, errBadLine) {
				say("* BYE that is no IMAP")
			}
			return
		}
		if len(args) < 2 {
			if !say("* BAD say a tag and a command") {
				return
			}
			continue
		}
		tag := args[0]
		var name, password string
		switch verb := strings.ToUpper(args[1]); {
		case verb == "CAPABILITY":
			say("* CAPABILITY %s", capabilities)
			say("%s OK done", tag)
			continue
		case verb == "NOOP":
			say("%s OK done", tag)
			continue
		case verb == "ID":
			say(`* ID ("name" "Axiom")`)
			say("%s OK done", tag)
			continue
		case verb == "LOGOUT":
			say("* BYE goodbye")
			say("%s OK done", tag)
			return
		case verb == "LOGIN" && len(args) == 4:
			name, password = args[2], args[3]
		case verb == "AUTHENTICATE" && len(args) >= 3 && strings.EqualFold(args[2], "PLAIN"):
			blob := ""
			if len(args) > 3 {
				blob = args[3]
			} else {
				if !say("+ ") {
					return
				}
				line, err := r.ReadSlice('\n')
				if err != nil {
					return
				}
				blob = strings.TrimSpace(string(line))
			}
			var ok bool
			if name, password, ok = plain(blob); !ok {
				say("%s BAD that is no PLAIN sign-in", tag)
				continue
			}
		default:
			say("%s BAD sign in first", tag)
			continue
		}
		axiom, err := s.o.Axiom.Open(ctx, wire.Opening{Kind: wire.IMAP, Name: name, Password: password, IP: ip(c).String()})
		if err != nil {
			code := "AUTHENTICATIONFAILED"
			if wire.Code(err) == wire.Later {
				code = "UNAVAILABLE"
			}
			say("%s NO [%s] %s", tag, code, oneLine(err.Error()))
			if wrong++; wrong >= wrongTries {
				say("* BYE too many wrong passwords")
				return
			}
			continue
		}
		if !say("%s OK signed in", tag) {
			_ = axiom.Close()
			return
		}
		splice(c, r, axiom, imapIdle)
		return
	}
}

// plain reads a PLAIN sign-in: \0name\0password in base64.
func plain(blob string) (name, password string, ok bool) {
	raw, err := base64.StdEncoding.DecodeString(blob)
	parts := strings.Split(string(raw), "\x00")
	if err != nil || len(parts) != 3 {
		return "", "", false
	}
	return parts[1], parts[2], true
}

var errBadLine = errors.New("a line that cannot be read")

// imapLine reads a command as words: atoms, quoted strings and literals. It
// is only for what comes before the sign-in, so everything is short.
func imapLine(r *bufio.Reader, say func(string, ...any) bool) ([]string, error) {
	out, total := []string{}, 0
	for {
		b, err := r.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				return nil, errBadLine
			}
			return nil, err
		}
		line := strings.TrimRight(string(b), "\r\n")
		if total += len(line); total > longestLine {
			return nil, errBadLine
		}
		literal := -1
		for line = strings.TrimLeft(line, " "); line != ""; line = strings.TrimLeft(line, " ") {
			switch line[0] {
			case '"':
				word, i := []byte{}, 1
				for ; i < len(line) && line[i] != '"'; i++ {
					if line[i] == '\\' && i+1 < len(line) {
						i++
					}
					word = append(word, line[i])
				}
				if i >= len(line) {
					return nil, errBadLine
				}
				out, line = append(out, string(word)), line[i+1:]
			case '{':
				n, ok := strings.CutSuffix(line[1:], "}")
				n, now := strings.CutSuffix(n, "+")
				size, err := strconv.Atoi(n)
				if !ok || err != nil || size < 0 || size > longestLine-total {
					return nil, errBadLine
				}
				if !now && !say("+ go on") {
					return nil, io.ErrClosedPipe
				}
				literal, line = size, ""
			default:
				word, rest, _ := strings.Cut(line, " ")
				out, line = append(out, word), rest
			}
		}
		if literal < 0 {
			return out, nil
		}
		buf := make([]byte, literal)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out, total = append(out, string(buf)), total+literal
	}
}

// pop3 answers what comes before the sign-in, and then joins the program to
// Axiom's own POP3 server.
func (s *Server) pop3(ctx context.Context, c net.Conn) {
	r := bufio.NewReaderSize(c, 1<<10)
	say := func(format string, a ...any) bool {
		_ = c.SetWriteDeadline(time.Now().Add(time.Minute))
		_, err := fmt.Fprintf(c, format+"\r\n", a...)
		return err == nil
	}
	_ = c.SetReadDeadline(time.Now().Add(signInWithin))
	if !say("+OK Axiom mail") {
		return
	}
	name := ""
	for wrong := 0; ; {
		b, err := r.ReadSlice('\n')
		if err != nil {
			return
		}
		verb, rest, _ := strings.Cut(strings.TrimRight(string(b), "\r\n"), " ")
		password := ""
		switch strings.ToUpper(verb) {
		case "CAPA":
			say("+OK\r\nUSER\r\nSASL PLAIN\r\nTOP\r\nUIDL\r\nRESP-CODES\r\n.")
			continue
		case "NOOP":
			say("+OK")
			continue
		case "QUIT":
			say("+OK goodbye")
			return
		case "USER":
			name = strings.TrimSpace(rest)
			say("+OK")
			continue
		case "PASS":
			password = rest
		case "AUTH":
			mech, blob, _ := strings.Cut(rest, " ")
			if !strings.EqualFold(mech, "PLAIN") {
				say("-ERR only PLAIN")
				continue
			}
			if blob == "" {
				if !say("+ ") {
					return
				}
				line, err := r.ReadSlice('\n')
				if err != nil {
					return
				}
				blob = strings.TrimSpace(string(line))
			}
			var ok bool
			if name, password, ok = plain(blob); !ok {
				say("-ERR that is no PLAIN sign-in")
				continue
			}
		default:
			say("-ERR sign in first")
			continue
		}
		axiom, err := s.o.Axiom.Open(ctx, wire.Opening{Kind: wire.POP3, Name: name, Password: password, IP: ip(c).String()})
		if err != nil {
			code := "AUTH"
			if wire.Code(err) == wire.Later {
				code = "SYS/TEMP"
			}
			say("-ERR [%s] %s", code, oneLine(err.Error()))
			if wrong++; wrong >= wrongTries {
				return
			}
			continue
		}
		if !say("+OK signed in") {
			_ = axiom.Close()
			return
		}
		splice(c, r, axiom, pop3Idle)
		return
	}
}
