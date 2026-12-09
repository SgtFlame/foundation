package chart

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

// The child process that rasterises one chart (048's question 2): the
// labels are records' text, and rasterising and font shaping are where a
// crafted input would hurt, so a server draws PNGs in a child process of
// the same binary, as ical.Child reads calendars: an empty environment but
// the request, stdin the chart as JSON, stdout the answer, 10 seconds, 256
// MB of heap and two children at a time.

// Limits on the child.
const (
	ChildTimeout = 10 * time.Second
	ChildMemory  = 256 << 20
	inputMax     = 1 << 20
	answerMax    = 32 << 20
)

const childEnv = "FOUNDATION_CHART_CHILD"

// Renderer draws a chart as a PNG: Child in a server, PNG in a test.
type Renderer func(ctx context.Context, c Chart) ([]byte, error)

var slots = make(chan struct{}, 2)

var childWait = ChildTimeout + 2*time.Second

// ChildRequested tells whether this process was started to draw one chart:
// a program offering Child calls it first thing in main, then ServeChild.
func ChildRequested() bool { return os.Getenv(childEnv) == "1" }

type answer struct {
	PNG   []byte `json:"png,omitempty"`
	Error string `json:"error,omitempty"`
}

// ServeChild draws one chart from stdin as a PNG to stdout and exits.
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
				done(answer{Error: "the chart needs too much memory to draw"}, 3)
			}
			if time.Since(begun) > ChildTimeout {
				done(answer{Error: "the chart takes too long to draw"}, 3)
			}
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, inputMax+1))
	if err != nil || len(raw) > inputMax {
		done(answer{Error: "the chart is too large to draw"}, 2)
	}
	var c Chart
	if err := json.Unmarshal(raw, &c); err != nil {
		done(answer{Error: "the chart is not a chart"}, 2)
	}
	b, err := PNG(c)
	if err != nil {
		done(answer{Error: "the chart could not be drawn"}, 2)
	}
	done(answer{PNG: b}, 0)
}

// Child draws charts in child processes of exe (this program, which calls
// ChildRequested and ServeChild first thing).
func Child(exe string) Renderer {
	return func(ctx context.Context, c Chart) ([]byte, error) {
		raw, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		if len(raw) > inputMax {
			return nil, errors.New("the chart is too large to draw")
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
		if jerr := json.Unmarshal(out.b.Bytes(), &a); jerr != nil || a.PNG == nil && a.Error == "" {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if run.Err() != nil {
				return nil, errors.New("the chart takes too long to draw")
			}
			if err != nil {
				return nil, errors.New("the chart could not be drawn safely")
			}
			return nil, errors.New("the chart could not be drawn")
		}
		if a.Error != "" {
			return nil, errors.New(a.Error)
		}
		return a.PNG, nil
	}
}

// InProcess draws in this process, for tests and programs without a child.
func InProcess(_ context.Context, c Chart) ([]byte, error) { return PNG(c) }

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
