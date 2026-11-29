package docx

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

// The child process that reads one Word document (forge 35d-1), as
// text.ChildTranscripts reads a transcript: a DOCX comes from a stranger
// and may be built to attack its reader, so a server never reads it in its
// own process. ChildReader reads it in a child process of the same binary
// with an empty environment but the request, stdin the bytes, stdout the
// JSON answer (capped), a time limit, a heap limit and two children at a
// time. A crash, a loop or a bomb ends the child, not the server.

// Limits on the child.
const (
	// ChildTimeout is how long a document's child may take.
	ChildTimeout = 20 * time.Second
	// ChildMemory is the heap a child may use before it is ended.
	ChildMemory = 512 << 20
	// answerMax caps the child's stdout: the images (as base64) and the
	// text, with room for the JSON around them.
	answerMax = MaxImagesBytes*4/3 + MaxUnzipped/2 + 1<<20
)

const childEnv = "FOUNDATION_DOCX_CHILD"

// Reader reads a Word document: ChildReader in a server, Read in tests.
type Reader func(ctx context.Context, raw []byte) (Result, error)

var slots = make(chan struct{}, 2)

// childWait is how long the parent waits before killing the child; a
// variable so tests can shorten it.
var childWait = ChildTimeout + 2*time.Second

// ChildRequested tells whether this process was started to read one Word
// document: a program offering ChildReader calls it first thing in main
// (and a test binary in TestMain), then ServeChild.
func ChildRequested() bool { return os.Getenv(childEnv) == "1" }

type answer struct {
	Result *Result `json:"result,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// ServeChild reads one document from stdin, writes the result as JSON to
// stdout and exits, ending itself when it passes its heap or time limit.
func ServeChild() {
	debug.SetMemoryLimit(ChildMemory / 2)
	debug.SetMaxStack(64 << 20)
	done := func(a answer, code int) {
		e := json.NewEncoder(os.Stdout)
		e.SetEscapeHTML(false)
		_ = e.Encode(a)
		os.Exit(code)
	}
	go func() {
		sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		start := time.Now()
		for range time.Tick(20 * time.Millisecond) {
			metrics.Read(sample)
			if sample[0].Value.Kind() == metrics.KindUint64 && sample[0].Value.Uint64() > ChildMemory {
				done(answer{Error: "the Word document needs too much memory to read"}, 3)
			}
			if time.Since(start) > ChildTimeout {
				done(answer{Error: "the Word document takes too long to read"}, 3)
			}
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, MaxBytes+1))
	if err != nil {
		done(answer{Error: "the Word document could not be read"}, 2)
	}
	res, err := Read(raw)
	if err != nil {
		done(answer{Error: err.Error()}, 0)
	}
	done(answer{Result: &res}, 0)
}

// ChildReader reads Word documents in child processes of exe (this
// program, which calls ChildRequested and ServeChild first thing).
func ChildReader(exe string) Reader {
	return func(ctx context.Context, raw []byte) (Result, error) {
		if len(raw) > MaxBytes {
			return Result{}, ErrTooLarge
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
		defer func() { <-slots }()
		run, cancel := context.WithTimeout(ctx, childWait)
		defer cancel()
		cmd := exec.CommandContext(run, exe)
		cmd.Env = []string{childEnv + "=1"}
		cmd.Dir = os.TempDir()
		cmd.Stdin = bytes.NewReader(raw)
		out := &capped{max: answerMax}
		cmd.Stdout = out
		cmd.Stderr = io.Discard
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		var a answer
		if jerr := json.Unmarshal(out.b.Bytes(), &a); jerr != nil || a.Result == nil && a.Error == "" {
			switch {
			case ctx.Err() != nil:
				return Result{}, ctx.Err()
			case run.Err() != nil:
				return Result{}, errors.New("the Word document takes too long to read")
			case err != nil:
				return Result{}, errors.New("the Word document could not be read safely")
			}
			return Result{}, errors.New("the Word document could not be read")
		}
		if a.Error != "" {
			return Result{}, errors.New(a.Error)
		}
		return *a.Result, nil
	}
}

// capped keeps at most max bytes.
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

// InProcess reads in this process: a Reader for tests, never a server's.
func InProcess(_ context.Context, raw []byte) (Result, error) { return Read(raw) }
