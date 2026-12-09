package read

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

// Limits on the child.
const (
	// ChildTimeout is how long one read may take.
	ChildTimeout = 10 * time.Second
	// ChildMemory is the heap a child may use before it is ended.
	ChildMemory = 256 << 20
	// answerMax caps the child's stdout.
	answerMax = 4 * MaxText * 2
)

const childEnv = "FOUNDATION_WEB_CHILD"

var slots = make(chan struct{}, 2)

// childWait is how long the parent waits before killing the child; a
// variable so tests can shorten it.
var childWait = ChildTimeout + 2*time.Second

// ChildRequested tells whether this process was started to read one web
// document: a program offering Child calls it first thing in main (and a
// test binary in TestMain), then ServeChild.
func ChildRequested() bool { return os.Getenv(childEnv) == "1" }

type answer struct {
	Output *Output `json:"output,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// ServeChild reads one Input (JSON) from stdin, writes the Output as JSON
// to stdout and exits, ending itself past its heap or time limit.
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
				done(answer{Error: "the page needs too much memory to read"}, 3)
			}
			if time.Since(start) > ChildTimeout {
				done(answer{Error: "the page takes too long to read"}, 3)
			}
		}
	}()
	var in Input
	if err := json.NewDecoder(io.LimitReader(os.Stdin, MaxInput*2)).Decode(&in); err != nil {
		done(answer{Error: "the request could not be read"}, 2)
	}
	out, err := Read(in)
	if err != nil {
		done(answer{Error: err.Error()}, 0)
	}
	done(answer{Output: &out}, 0)
}

// Child reads in child processes of exe (this program, which calls
// ChildRequested and ServeChild first thing).
func Child(exe string) Reader {
	return func(ctx context.Context, in Input) (Output, error) {
		if len(in.Body) > MaxInput {
			return Output{}, errors.New("the document is too large to read")
		}
		raw, err := json.Marshal(in)
		if err != nil {
			return Output{}, err
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return Output{}, ctx.Err()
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
		runErr := cmd.Run()
		var a answer
		if jerr := json.Unmarshal(out.b.Bytes(), &a); jerr != nil || a.Output == nil && a.Error == "" {
			switch {
			case ctx.Err() != nil:
				return Output{}, ctx.Err()
			case run.Err() != nil:
				return Output{}, errors.New("the page takes too long to read")
			case runErr != nil:
				return Output{}, errors.New("the page could not be read safely")
			}
			return Output{}, errors.New("the page could not be read")
		}
		if a.Error != "" {
			return Output{}, errors.New(a.Error)
		}
		return *a.Output, nil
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
func InProcess(_ context.Context, in Input) (Output, error) { return Read(in) }
