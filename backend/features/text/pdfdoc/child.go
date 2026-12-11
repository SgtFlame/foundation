package pdfdoc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

// The child process that draws one document (055's question 3): the text
// is records' and customers' text, and font encoding and layout are where a
// crafted input would hurt, so a server draws PDFs in a child process of the
// same binary, as chart.Child draws charts: an empty environment but the
// request, stdin the document as JSON, stdout the answer, 10 seconds, 256 MB
// of heap and two children at a time.

// Limits on the child.
const (
	ChildTimeout = 10 * time.Second
	ChildMemory  = 256 << 20
	inputMax     = 4 << 20
	answerMax    = 32 << 20
)

const childEnv = "FOUNDATION_PDF_CHILD"

// Renderer draws a document as a PDF: Child in a server, InProcess in a test.
type Renderer func(ctx context.Context, d Doc) ([]byte, error)

var slots = make(chan struct{}, 2)

var childWait = ChildTimeout + 2*time.Second

// ChildRequested tells whether this process was started to draw one document:
// a program offering Child calls it first thing in main, then ServeChild.
func ChildRequested() bool { return os.Getenv(childEnv) == "1" }

type answer struct {
	PDF   []byte `json:"pdf,omitempty"`
	Error string `json:"error,omitempty"`
}

// ServeChild draws one document from stdin as a PDF to stdout and exits.
func ServeChild() {
	debug.SetMemoryLimit(ChildMemory / 2)
	debug.SetMaxStack(32 << 20)
	done := func(a answer, code int) {
		_ = json.NewEncoder(os.Stdout).Encode(a)
		os.Exit(code)
	}
	go func() {
		sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		begun := time.Now()
		for range time.Tick(20 * time.Millisecond) {
			metrics.Read(sample)
			if sample[0].Value.Kind() == metrics.KindUint64 && sample[0].Value.Uint64() > ChildMemory {
				done(answer{Error: "the document needs too much memory to draw"}, 3)
			}
			if time.Since(begun) > ChildTimeout {
				done(answer{Error: "the document takes too long to draw"}, 3)
			}
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, inputMax+1))
	if err != nil || len(raw) > inputMax {
		done(answer{Error: "the document is too large to draw"}, 2)
	}
	var d Doc
	if err := json.Unmarshal(raw, &d); err != nil {
		done(answer{Error: "the document is not a layout"}, 2)
	}
	b, err := PDF(d)
	if err != nil {
		done(answer{Error: err.Error()}, 2)
	}
	done(answer{PDF: b}, 0)
}

// Child draws documents in child processes of exe (this program, which calls
// ChildRequested and ServeChild first thing).
func Child(exe string) Renderer {
	return func(ctx context.Context, d Doc) ([]byte, error) {
		if err := Check(d); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		if len(raw) > inputMax {
			return nil, errors.New("the document is too large to draw")
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-slots }()
		run, cancel := context.WithTimeout(ctx, childWait)
		defer cancel()
		cmd := exec.CommandContext(run, exe)
		cmd.Env = []string{childEnv + "=1"}
		cmd.Dir = os.TempDir()
		cmd.Stdin = bytes.NewReader(raw)
		var out capped
		out.max = answerMax
		cmd.Stdout = &out
		cmd.Stderr = io.Discard
		cmd.WaitDelay = time.Second
		err = cmd.Run()
		var a answer
		if jerr := json.Unmarshal(out.b.Bytes(), &a); jerr != nil || a.PDF == nil && a.Error == "" {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if run.Err() != nil {
				return nil, errors.New("the document takes too long to draw")
			}
			if err != nil {
				return nil, errors.New("the document could not be drawn safely")
			}
			return nil, errors.New("the document could not be drawn")
		}
		if a.Error != "" {
			return nil, errors.New(a.Error)
		}
		return a.PDF, nil
	}
}

// InProcess draws in this process, for tests and programs without a child.
func InProcess(_ context.Context, d Doc) ([]byte, error) { return PDF(d) }

type capped struct {
	b   bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
