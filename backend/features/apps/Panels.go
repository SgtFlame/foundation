package apps

import (
	"fmt"
	"regexp"
	"slices"
)

// Panel is a view an app places in another app's page (forge 40f): a host
// such as mail:thread shows the panels of every installed app that names
// it, each opened as its own page, <appId>/panel:<id>, in its own app's
// context, with the params the host gives as its prefab's props. The CRM
// places its contact panel in Mail's thread view this way, though Mail
// does not require the CRM (the CRM requires Mail).
type Panel struct {
	ID string `json:"id"`
	// Host is the slot it goes in, <app>:<place>, as the host's
	// app.panels node names it (mail:thread).
	Host   string `json:"host"`
	Prefab string `json:"prefab"`
	Title  string `json:"title,omitempty"`
	// Description is what it shows, for a model.
	Description string `json:"description,omitempty"`
}

// PanelPage is the page name of an app's panel, after "<appId>/".
const PanelPage = "panel:"

var hostName = regexp.MustCompile(`^[a-z][A-Za-z0-9-]*:[a-z][A-Za-z0-9-]*$`)

// FindPanel is one of a manifest's panels.
func (m Manifest) FindPanel(id string) (Panel, bool) {
	i := slices.IndexFunc(m.Panels, func(p Panel) bool { return p.ID == id })
	if i < 0 {
		return Panel{}, false
	}
	return m.Panels[i], true
}

func (c *check) panels() {
	seen := map[string]bool{}
	for _, p := range c.m.Panels {
		path := "panels[" + p.ID + "]"
		switch {
		case !toolName.MatchString(p.ID):
			c.add(path+".id", fmt.Sprintf("%q is not a panel id", p.ID), "use one word of letters and digits, such as contact")
		case seen[p.ID]:
			c.add(path+".id", fmt.Sprintf("the panel %s is declared twice", p.ID), "")
		}
		seen[p.ID] = true
		if !hostName.MatchString(p.Host) {
			c.add(path+".host", fmt.Sprintf("%q is not a host", p.Host), "name the slot as <app>:<place>, such as mail:thread")
		}
		pf, ok := c.prefab(p.Prefab)
		if !ok {
			c.add(path+".prefab", fmt.Sprintf("there is no prefab %q", p.Prefab), "make it with prefab.create first (prefab.list lists them)")
			continue
		}
		c.owned(path+".prefab", "the prefab "+p.Prefab, pf.Owner)
	}
}
