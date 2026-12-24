package impl

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/services"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// maxClientTools bounds the client tools a message may declare.
const maxClientTools = 20

// waiting is a tool call its round is paused on, until Answer.
type waiting struct {
	owner   features.Principal
	answers chan conversationservice.AnswerArgs
	srv     *services.Server // where answers from other processes arrive
}

// answerSubject is where a call's answer arrives from another process.
func answerSubject(roundID uint64, callID string) string {
	return services.WaitSubject(Service, "answer", strconv.FormatUint(roundID, 10), callID)
}

// Service is the conversation service's name on the wire.
const Service = "conversation"

func waitKey(roundID uint64, callID string) string {
	return strconv.FormatUint(roundID, 10) + "/" + callID
}

// expect makes the place a call's answer arrives, before the browser hears
// of the call.
func (s *service) expect(owner features.Principal, roundID uint64, callID string) *waiting {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := &waiting{owner: owner, answers: make(chan conversationservice.AnswerArgs, 1)}
	if s.calls != nil {
		srv, err := services.ServeAt(s.calls.NC, answerSubject(roundID, callID), Service, services.Unary(s.deliver), s.callOpts...)
		if err != nil {
			log.With("roundId", roundID, "callId", callID).Warn(context.Background(), "answers from other processes cannot reach call %s: %v", callID, err)
		}
		w.srv = srv
	}
	s.waiting[waitKey(roundID, callID)] = w
	return w
}

func (s *service) waitingFor(roundID uint64, callID string) *waiting {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiting[waitKey(roundID, callID)]
}

func (s *service) forget(roundID uint64, callID string) {
	s.mu.Lock()
	w := s.waiting[waitKey(roundID, callID)]
	delete(s.waiting, waitKey(roundID, callID))
	s.mu.Unlock()
	if w != nil && w.srv != nil {
		go w.srv.Stop()
	}
}

// gate pauses a round's calls for its user: Approve for writes, RunClient
// for the browser's tools. Both end when the round is stopped.
type gate struct {
	s    *service
	args conversationservice.SendArgs
	r    *round
}

func (g gate) wait(call tools.ToolCall, d time.Duration) (conversationservice.AnswerArgs, error) {
	defer g.s.forget(call.RoundID, call.CallID)
	w := g.s.waitingFor(call.RoundID, call.CallID)
	if w == nil {
		return conversationservice.AnswerArgs{}, errors.New("the call was not expected")
	}
	var timeout <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case a := <-w.answers:
		return a, nil
	case <-timeout:
		return conversationservice.AnswerArgs{}, tools.ErrTimeout
	case <-g.args.Context().Done():
		return conversationservice.AnswerArgs{}, context.Cause(g.args.Context())
	}
}

func (g gate) Approve(call tools.ToolCall) (tools.Approval, error) {
	a, err := g.wait(call, tools.WaitForUser)
	if err != nil {
		return tools.ApprovalDenied, err
	}
	if a.Approval == tools.ApprovalAlways {
		g.s.allow(g.args, g.r, call.Name)
	}
	return a.Approval, nil
}

func (g gate) RunClient(call tools.ToolCall, d time.Duration) (json.RawMessage, error) {
	a, err := g.wait(call, d)
	switch {
	case err != nil:
		return nil, err
	case a.Error != "":
		return nil, errors.New(clip(a.Error, 2000))
	}
	return a.Result, nil
}

// allow stores "Always allow" for a tool in the conversation.
func (s *service) allow(args conversationservice.SendArgs, r *round, name string) {
	var allowed []string
	_ = json.Unmarshal([]byte(r.conversation.AllowedTools), &allowed)
	if slices.Contains(allowed, name) {
		return
	}
	allowed = append(allowed, name)
	stored, _ := json.Marshal(allowed)
	r.conversation.AllowedTools = string(stored)
	persist := context.WithoutCancel(args.Context())
	if err := s.db.WithContext(persist).Model(&r.conversation).Update("allowed_tools", r.conversation.AllowedTools).Error; err != nil {
		log.With("conversationId", r.conversation.ID).Error(persist, err, "cannot store the tools allowed in conversation %d", r.conversation.ID)
	}
}

// allowed is the conversation's "Always allow" tools.
func allowed(r *round) map[string]bool {
	var names []string
	_ = json.Unmarshal([]byte(r.conversation.AllowedTools), &names)
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out
}

// maxUsedTools bounds how many tools a conversation's rounds keep sending
// because earlier ones called them.
const maxUsedTools = 20

// usedTools are the tools the rounds sent as history called, the latest
// first.
func (s *service) usedTools(args features.ServiceArgs, r *round) []string {
	if len(r.history) == 0 {
		return nil
	}
	ids := make([]uint64, len(r.history))
	for i, h := range r.history {
		ids[i] = h.ID
	}
	var names []string
	err := s.owned(args).Model(&tools.ToolCall{}).Where("round_id IN ? AND name <> ?", ids, tools.FinderID).
		Group("name").Order("MAX(id) DESC").Limit(maxUsedTools).Pluck("name", &names).Error
	if err != nil {
		log.With("conversationId", r.conversation.ID).Warn(args.Context(), "cannot read the tools the conversation used, so the model finds them again: %v", err)
	}
	return names
}

// checkClientTools rejects client tools the browser may not declare.
func checkClientTools(args conversationservice.SendArgs) *features.ServiceResponse {
	if len(args.ClientTools) > maxClientTools {
		return args.Fail(400, log.Code("too_many_client_tools").Errorf("a message declares at most %d client tools", maxClientTools))
	}
	for _, t := range args.ClientTools {
		switch {
		case t.ID == "" || len(t.ID) > 64:
			return args.Fail(400, log.Code("invalid_client_tool").New("a client tool needs a name of at most 64 characters"))
		case t.Effect != tools.EffectRead && t.Effect != tools.EffectUI:
			return args.Fail(400, log.Code("invalid_client_tool").With("tool", t.ID).Errorf("client tool %s must be read or ui, not %q", t.ID, t.Effect))
		case len(t.Input) > 0 && !json.Valid(t.Input):
			return args.Fail(400, log.Code("invalid_client_tool").With("tool", t.ID).Errorf("client tool %s has an invalid input schema", t.ID))
		}
	}
	return nil
}

// citer numbers a round's tool results as its next citations, after its
// context: a segment already cited keeps its number. New ones are stored
// and the round's sources sent again.
type citer struct {
	mu   sync.Mutex
	s    *service
	args conversationservice.SendArgs
	r    *round
	emit func(conversationservice.SendEvent)
}

func (c *citer) cite(segments []retrieval.Scored) []retrieval.Scored {
	c.mu.Lock()
	defer c.mu.Unlock()
	numbered, cited := tools.Cite(func(source, key string) (int, bool) {
		at := slices.IndexFunc(c.r.segments, func(rs retrieval.RoundSegment) bool { return rs.SourceID == source && rs.SegmentKey == key })
		if at < 0 {
			return 0, false
		}
		return c.r.segments[at].Number, true
	}, len(c.r.segments), segments)
	segments = numbered
	added := make([]retrieval.RoundSegment, len(cited))
	for i, seg := range cited {
		added[i] = retrieval.RoundSegmentFrom(c.r.round.ID, c.r.round.Tenanted, seg)
	}
	if len(added) == 0 {
		return segments
	}
	persist := context.WithoutCancel(c.args.Context())
	if err := c.s.db.WithContext(persist).Create(&added).Error; err != nil {
		log.With("roundId", c.r.round.ID).Error(persist, err, "cannot store the tool citations of round %d", c.r.round.ID)
	}
	c.r.segments = append(c.r.segments, added...)
	c.emit(conversationservice.SendEvent{Kind: conversationservice.EventSources, Segments: slices.Clone(c.r.segments)})
	return segments
}
