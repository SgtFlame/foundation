// Package pop3store is a small POP3 server (RFC 1939) over one account of
// the mail store, for programs that speak nothing better (forge 23h). It
// begins after the sign-in, which whoever listens does. It shows the
// account's INBOX as it was when the session began; what is deleted goes to
// Trash when the session is ended properly.
package pop3store

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/mailstore"
)

const (
	idle    = 10 * time.Minute // RFC 1939 asks for at least this
	longest = 512
)

// Capabilities are CAPA's lines after the sign-in.
var Capabilities = []string{"TOP", "UIDL", "RESP-CODES", "PIPELINING"}

type entry struct {
	mailstore.Message
	gone bool
}

type session struct {
	ctx      context.Context
	acc      *mailstore.Account
	w        *bufio.Writer
	list     []entry
	validity uint32
}

// Serve runs a session that is signed in until it ends.
func Serve(ctx context.Context, conn net.Conn, acc *mailstore.Account) error {
	f, _, err := acc.Folder(ctx, "INBOX")
	if err != nil {
		return err
	}
	msgs, err := acc.Messages(ctx, "INBOX")
	if err != nil {
		return err
	}
	s := &session{ctx: ctx, acc: acc, w: bufio.NewWriter(conn), validity: f.Validity}
	for _, m := range msgs {
		s.list = append(s.list, entry{Message: m})
	}
	r := bufio.NewReaderSize(conn, longest)
	for {
		_ = conn.SetDeadline(time.Now().Add(idle))
		line, err := r.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				s.say("-ERR the line is too long")
				_ = s.w.Flush()
			}
			return nil // it broke off: nothing is deleted
		}
		verb, rest, _ := strings.Cut(strings.TrimSpace(string(line)), " ")
		if strings.EqualFold(verb, "QUIT") {
			err := s.quit()
			_ = s.w.Flush()
			return err
		}
		if err := s.do(strings.ToUpper(verb), strings.Fields(rest)); err != nil {
			return err
		}
		if err := s.w.Flush(); err != nil {
			return nil
		}
	}
}

func (s *session) say(format string, a ...any) { fmt.Fprintf(s.w, format+"\r\n", a...) }

func (s *session) at(args []string) (int, bool) {
	if len(args) > 0 {
		if n, err := strconv.Atoi(args[0]); err == nil && n >= 1 && n <= len(s.list) && !s.list[n-1].gone {
			return n - 1, true
		}
	}
	s.say("-ERR no such message")
	return 0, false
}

func (s *session) uid(m entry) string { return fmt.Sprintf("%d-%d", s.validity, m.UID) }

func (s *session) do(verb string, args []string) error {
	// each writes a line of every message there, or of the one named
	each := func(line func(entry) string) {
		if len(args) > 0 {
			if i, ok := s.at(args); ok {
				s.say("+OK %d %s", i+1, line(s.list[i]))
			}
			return
		}
		s.say("+OK")
		for i, m := range s.list {
			if !m.gone {
				s.say("%d %s", i+1, line(m))
			}
		}
		s.say(".")
	}
	switch verb {
	case "NOOP":
		s.say("+OK")
	case "CAPA":
		s.say("+OK")
		for _, c := range Capabilities {
			s.say("%s", c)
		}
		s.say(".")
	case "STAT":
		n, size := 0, int64(0)
		for _, m := range s.list {
			if !m.gone {
				n, size = n+1, size+m.Size
			}
		}
		s.say("+OK %d %d", n, size)
	case "LIST":
		each(func(m entry) string { return strconv.FormatInt(m.Size, 10) })
	case "UIDL":
		each(s.uid)
	case "RETR", "TOP":
		i, ok := s.at(args)
		if !ok {
			return nil
		}
		lines := -1
		if verb == "TOP" {
			n, err := 0, error(nil)
			if len(args) < 2 {
				err = errors.New("none")
			} else {
				n, err = strconv.Atoi(args[1])
			}
			if err != nil || n < 0 {
				s.say("-ERR say how many lines")
				return nil
			}
			lines = n
		}
		raw, err := s.acc.Raw(s.ctx, s.list[i].Message)
		if err != nil {
			s.say("-ERR [SYS/TEMP] the message cannot be read now")
			return nil
		}
		s.say("+OK %d octets", len(raw))
		s.write(raw, lines)
	case "DELE":
		if i, ok := s.at(args); ok {
			s.list[i].gone = true
			s.say("+OK")
		}
	case "RSET":
		for i := range s.list {
			s.list[i].gone = false
		}
		s.say("+OK")
	default:
		s.say("-ERR this server does not know %.20q", verb)
	}
	return nil
}

// write sends a message with its dots doubled: all of it, or its headers
// and so many lines of its text.
func (s *session) write(raw []byte, lines int) {
	text := false
	for len(raw) > 0 {
		var line []byte
		line, raw, _ = bytes.Cut(raw, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if text && lines == 0 {
			break
		}
		if text && lines > 0 {
			lines--
		}
		if len(line) == 0 {
			text = true
		}
		if bytes.HasPrefix(line, []byte(".")) {
			_ = s.w.WriteByte('.')
		}
		_, _ = s.w.Write(line)
		_, _ = s.w.WriteString("\r\n")
	}
	s.say(".")
}

func (s *session) quit() error {
	for _, m := range s.list {
		if !m.gone {
			continue
		}
		if _, _, err := s.acc.Copy(s.ctx, m.Message, "Trash"); err != nil && !errors.Is(err, mailstore.ErrNoFolder) {
			s.say("-ERR [SYS/TEMP] some messages were not deleted")
			return err
		}
		if err := s.acc.Remove(s.ctx, "INBOX", m.UID); err != nil {
			s.say("-ERR [SYS/TEMP] some messages were not deleted")
			return err
		}
	}
	s.say("+OK")
	return nil
}
