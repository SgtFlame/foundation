package toolsnodes

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// Recording an agent's calls (forge 49a-3): an Agent node given a Recorder
// graph hands that function graph each model call and each tool call once
// it ends, whole, and while the run lasts a "live" view of the model call
// under way (its text so far and the tool calls running), at most every
// LiveEvery. The graph keeps them where people can read them (an
// assignment's transcript) and shows the live view (an ephemeral signal).
// A failing recorder is logged and never fails the run.

// LiveEvery is the least time between two live views of one run.
var LiveEvery = 400 * time.Millisecond

// recordCut is the most a recorded text keeps, its start and its end.
const recordCut = 32 << 10

// liveCut is the most of a model call's text a live view carries: its end.
const liveCut = 8 << 10

type recorder struct {
	x     *cognition.Exec
	d     Deps
	graph string
	ctx   any
	level string
	m     ModelSettings

	mu       sync.Mutex
	seq      int
	seen     int // messages of the history already recorded
	step     int
	text     strings.Builder
	running  map[string]tools.ToolCall
	lastLive time.Time
	failed   bool
}

func newRecorder(x *cognition.Exec, d Deps, graph string, ctx any, level string, m ModelSettings) *recorder {
	return &recorder{x: x, d: d, graph: graph, ctx: ctx, level: level, m: m, step: 1, running: map[string]tools.ToolCall{}}
}

// send hands one call (or a live view) to the recorder graph; mu is held.
func (r *recorder) send(call map[string]any) {
	if _, err := r.x.Call(r.graph, cognition.Values{"call": call, "context": r.ctx}); err != nil && !r.failed {
		r.failed = true // said once per run
		tools.Log.With("graph", r.graph).Warn(r.x.Context(), "the Agent node's recorder failed: %v", err)
	}
}

// delta adds streamed text to the model call under way.
func (r *recorder) delta(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.text.WriteString(text)
	if time.Since(r.lastLive) >= LiveEvery {
		r.live()
	}
}

// live sends the live view; mu is held.
func (r *recorder) live() {
	r.lastLive = time.Now()
	text := r.text.String()
	if len(text) > liveCut {
		text = "…" + text[len(text)-liveCut:]
	}
	calls := []any{}
	for _, c := range r.running {
		calls = append(calls, map[string]any{"id": c.CallID, "name": c.Name, "status": string(c.Status), "args": parsed(cut(c.Args))})
	}
	r.send(map[string]any{"kind": "live", "step": r.step, "text": text, "running": calls})
}

// modelCall records one model call: what was new in its history since
// the last, the tools offered (on the first), the reply, the calls it
// asked for, and what it cost.
func (r *recorder) modelCall(mc tools.ModelCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	msgs := mc.Request.Messages
	var fresh []chatservice.Message
	if r.seen < len(msgs) {
		fresh = msgs[r.seen:]
	}
	r.seen = len(msgs) + 1 // the reply, which the next call's history holds
	resp := mc.Response
	call := map[string]any{"kind": "model", "seq": r.seq, "step": mc.Step, "model": resp.Model, "messages": messagesOf(fresh),
		"reply": cut(resp.Message.Content), "toolCalls": toolCallsOf(resp.Message.ToolCalls), "status": int(resp.Common.Code),
		"error": "", "startedAt": mc.Started.UTC().Format(time.RFC3339Nano), "ms": mc.Took.Milliseconds()}
	if mc.Step == 1 {
		call["system"] = cut(mc.Request.System)
		names := []string{}
		for _, t := range mc.Request.Tools {
			names = append(names, t.Name)
		}
		call["tools"] = names
	}
	if resp.Common.Code >= 300 {
		call["error"] = resp.Common.Message
	}
	u := UsageOf(r.x, r.d, r.level, r.m, resp.Model, 1, []chatservice.Usage{resp.Usage})
	call["tokensIn"], call["tokensOut"] = resp.Usage.InputTokens, resp.Usage.OutputTokens+resp.Usage.ThinkingTokens
	micros, _ := u["costMicros"].(int64)
	call["costUsd"] = float64(micros) / 1e6
	r.send(call)
	r.text.Reset()
	r.step = mc.Step + 1
}

// toolCall follows a tool call: running ones show in the live view, an
// ended one is recorded.
func (r *recorder) toolCall(c tools.ToolCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !c.Status.Ended() {
		r.running[c.CallID] = c
		r.live()
		return
	}
	delete(r.running, c.CallID)
	r.seq++
	r.send(map[string]any{"kind": "tool", "seq": r.seq, "step": c.Step, "id": c.CallID, "tool": c.Name, "title": c.Title,
		"args": parsed(cut(c.Args)), "output": parsed(cut(c.Result)), "summary": c.Summary, "status": string(c.Status),
		"approval": string(c.Approval), "error": c.Error, "ms": c.DurationMs,
		"startedAt": time.Now().Add(-time.Duration(c.DurationMs) * time.Millisecond).UTC().Format(time.RFC3339Nano)})
	r.live()
}

// cut keeps a long text's start and end.
func cut(s string) string {
	if len(s) <= recordCut {
		return s
	}
	return s[:recordCut/2] + "\n…\n" + s[len(s)-recordCut/2:]
}

func messagesOf(msgs []chatservice.Message) []any {
	out := []any{}
	for _, m := range msgs {
		v := map[string]any{"role": string(m.Role)}
		if m.Content != "" {
			v["content"] = cut(m.Content)
		}
		if len(m.ToolCalls) > 0 {
			v["toolCalls"] = toolCallsOf(m.ToolCalls)
		}
		if len(m.Results) > 0 {
			rs := []any{}
			for _, res := range m.Results {
				rs = append(rs, map[string]any{"id": res.CallID, "name": res.Name, "result": parsed(cut(string(res.Result)))})
			}
			v["results"] = rs
		}
		out = append(out, v)
	}
	return out
}

func toolCallsOf(calls []chatservice.ToolCall) []any {
	out := []any{}
	for _, c := range calls {
		var args any = map[string]any{}
		if len(c.Args) > 0 {
			args = parsed(cut(string(json.RawMessage(c.Args))))
		}
		out = append(out, map[string]any{"id": c.ID, "name": c.Name, "args": args})
	}
	return out
}
