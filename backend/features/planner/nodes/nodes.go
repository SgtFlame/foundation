// Package plannernodes contributes Plan schedule (forge 46b), the
// planner's deterministic scheduler as a pure node in every graph kind.
package plannernodes

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/planner"
)

const source = "planner"

// PlanID is the Plan schedule node.
const PlanID = "planner.plan"

// Contribute registers the node.
func Contribute(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: PlanID, Source: source, Order: 480}, Title: "Plan schedule", Category: "Time",
		Description: "Places a person's tasks in their free time, deterministically (the same input gives the same plan): tasks with the least slack to a hard due first, then priority times project weight, then due, then rank; each task's chunks in the earliest free time of its hours (work, any, or a named window of the profile), long chunks in focus windows first, with breaks between blocks, no new blocks on a day over the meeting cap, and every chunk after its blockers' last. Blocks of the previous plan that start within the freeze stay, later ones stay where moving them gains nothing, and pinned blocks stay until they end. Gives the blocks and, per task, a status (scheduled, atRisk, late, unplanned) with reasons a chat can explain. Writes nothing.",
		Example:     "Plan schedule of the caller's estimated tasks over their calendar's busy time and planner profile, for a preview the chat explains",
		Tags:        []string{"plan", "schedule", "tasks", "calendar", "time blocking", "planner", "deadline", "free time"},
		Sample:      cognition.Values{"blocks": []any{}, "tasks": []any{}, "summary": map[string]any{"scheduled": 0, "atRisk": 0, "late": 0, "unplanned": 0, "plannedMinutes": 0}},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "profile", Name: "Profile", Type: "json", Optional: true, Description: "{zone, workingHours, focusWindows, windows: {name: week}, maxMeetingMinutesPerDay, breakMinutes, planDays, freezeMinutes}, a week being {mon: [{start: \"09:00\", end: \"17:00\"}], …}; UTC, 9 to 5 on weekdays and the defaults (break 10, 14 days, freeze 30) for what is missing"},
				{ID: "busy", Name: "Busy", Type: "json", Optional: true, Description: "Busy time: [{start, end, meeting}] in RFC 3339; meeting counts against the meeting cap"},
				{ID: "tasks", Name: "Tasks", Type: "json", Optional: true, Description: "The tasks to place: [{id, title, estimateMinutes, spentMinutes, minChunkMinutes (0: one block), due (YYYY-MM-DD), deadlineKind (hard or soft), priority, projectWeight (1 to 5), start (YYYY-MM-DD), hours, blockedBy: [ids], rank}]"},
				{ID: "others", Name: "Other blockers", Type: "json", Optional: true, Description: "Blockers that are not among the tasks: {id: {title, done, end}} or [{id, title, done, end}]; a blocker in neither leaves its task unplanned"},
				{ID: "pinned", Name: "Pinned", Type: "json", Optional: true, Description: "Blocks a person placed: [{task, start, end}], kept until they end"},
				{ID: "previous", Name: "Previous", Type: "json", Optional: true, Description: "The last plan's blocks: [{task, start, end}]"},
				{ID: "now", Name: "Now", Type: "string", Optional: true, Description: "When the plan starts, RFC 3339; the run's time when unconnected"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("blocks", "Blocks", "json", "The blocks by start: [{task, chunk, start, end, pinned}]"),
				cognition.DataPin("tasks", "Tasks", "json", "Each task in the order placed: [{task, title, status, reasons, plannedMinutes, end}]"),
				cognition.DataPin("summary", "Summary", "json", "{scheduled, atRisk, late, unplanned, plannedMinutes}: how many tasks have each status, and the minutes placed"),
			},
		},
		Run: func(_ *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var input planner.Input
			if list, ok := in["others"].([]any); ok { // [{id, …}] as well as {id: {…}}
				byID := map[string]any{}
				for _, o := range list {
					if m, ok := o.(map[string]any); ok {
						if id, ok := m["id"].(string); ok {
							byID[id] = m
						}
					}
				}
				in = cognition.Values{"profile": in["profile"], "busy": in["busy"], "tasks": in["tasks"], "others": byID, "pinned": in["pinned"], "previous": in["previous"], "now": in["now"]}
			}
			for pin, into := range map[string]any{"profile": &input.Profile, "busy": &input.Busy, "tasks": &input.Tasks, "others": &input.Others, "pinned": &input.Pinned, "previous": &input.Previous} {
				if err := decode(in[pin], into); err != nil {
					return nil, "", fmt.Errorf("%s: %w", pin, err)
				}
			}
			input.Now = time.Now().UTC()
			if s, _ := cognition.Get[string](in, "now"); s != "" {
				t, err := time.Parse(time.RFC3339, s)
				if err != nil {
					return nil, "", fmt.Errorf("now: %q is not an RFC 3339 time", s)
				}
				input.Now = t
			}
			out, err := planner.Plan(input)
			if err != nil {
				return nil, "", err
			}
			counts := map[string]int{planner.Scheduled: 0, planner.AtRisk: 0, planner.Late: 0, planner.Unplanned: 0}
			minutes := 0
			for _, t := range out.Tasks {
				counts[t.Status]++
				minutes += t.PlannedMinutes
			}
			blocks, err := plain(out.Blocks)
			if err != nil {
				return nil, "", err
			}
			tasks, err := plain(out.Tasks)
			if err != nil {
				return nil, "", err
			}
			summary := map[string]any{"plannedMinutes": minutes}
			for k, v := range counts {
				summary[k] = v
			}
			return cognition.Values{"blocks": blocks, "tasks": tasks, "summary": summary}, "", nil
		},
	})
}

// decode reads a pin's value into a planner type; numbers given with a
// fraction (records keep numbers as floats) are rounded down.
func decode(v any, into any) error {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(wholeNumbers(v))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func wholeNumbers(v any) any {
	switch x := v.(type) {
	case float64:
		return float64(int64(x))
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = wholeNumbers(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = wholeNumbers(e)
		}
		return out
	}
	return v
}

func plain(v any) ([]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := []any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
