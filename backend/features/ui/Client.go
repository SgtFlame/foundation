package ui

// Client is what the browser tells a session about itself (forge 87a-1):
// its form factor, from the window's width and pointer, sent on ui.open
// and again by ui.client when it changes. Render functions read it with
// Render.Client, prefabs as client.<field> bindings and in = expressions;
// queries never see it.
type Client struct {
	FormFactor string `json:"formFactor,omitempty"` // phone, tablet or desktop
}

// The form factors a browser may send.
const (
	FormPhone   = "phone"
	FormTablet  = "tablet"
	FormDesktop = "desktop"
)

// clientState is the view state a session keeps its client under, so a
// change re-renders exactly what read it.
const clientState = "__client"

// Normal is the client with what is not known left out.
func (c Client) Normal() Client {
	switch c.FormFactor {
	case FormPhone, FormTablet, FormDesktop:
	default:
		c.FormFactor = ""
	}
	return c
}

func (c Client) value() map[string]any {
	out := map[string]any{}
	if c.FormFactor != "" {
		out["formFactor"] = c.FormFactor
	}
	return out
}

// Client reads what the browser said about itself at a dotted path
// (formFactor); nil when it said nothing.
func (r *Render) Client(path string) any {
	if path == "" {
		return r.State(clientState)
	}
	return r.State(clientState + "." + path)
}

// FormFactor is the viewer's form factor, "" when the browser sent none
// (a desktop page then).
func (r *Render) FormFactor() string {
	v, _ := r.Client("formFactor").(string)
	return v
}

// FormFactor is the viewer's form factor, as a handler sees it.
func (h *Handle) FormFactor() string {
	v, _ := getPath(h.s.state, clientState+".formFactor").(string)
	return v
}

// SetClient takes what the browser says about itself now (ui.client) and
// sends what that changes.
func (s *Session) SetClient(c Client) {
	c = c.Normal()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	cur, _ := s.state[clientState].(map[string]any)
	if equalJSON(cur, c.value()) {
		return
	}
	s.state[clientState] = c.value()
	s.changed = append(s.changed, "state."+clientState)
	s.flush(nil)
}
