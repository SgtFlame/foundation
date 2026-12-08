package apps

import (
	"fmt"
	"slices"
	"strings"
)

// Phone is how an app is laid out on a phone (forge 87a-1): bottom tabs
// in place of the frame's navigation, a home of its own, pages drawn by
// another prefab or variant, and a frame of its own. A page it leaves out
// renders its desktop prefab, drawn compactly by the renderers. Set whole
// by app.setPhone.
type Phone struct {
	// Nav are the bottom tabs, at most MaxPhoneTabs; empty is the
	// manifest's nav, its first MaxPhoneTabs items.
	Nav []NavItem `json:"nav,omitempty"`
	// Home is the route a phone opens on; empty is the manifest's home.
	Home string `json:"home,omitempty"`
	// Pages override pages' prefab or variant on a phone, by route.
	Pages []PhonePage `json:"pages,omitempty"`
	// Frame is the prefab around every page on a phone (prefab.<id>);
	// empty is the manifest's frame, which sees the form factor.
	Frame string `json:"frame,omitempty"`
}

// PhonePage draws one of the app's pages, by its route, on a phone: by
// another prefab, which takes the same route params, or by a variant of
// its own prefab (or of Prefab, when both are given).
type PhonePage struct {
	Route   string `json:"route"`
	Prefab  string `json:"prefab,omitempty"`
	Variant string `json:"variant,omitempty"`
}

// MaxPhoneTabs is how many bottom tabs a phone shows.
const MaxPhoneTabs = 5

// Empty reports whether the phone section changes nothing.
func (p *Phone) Empty() bool {
	return p == nil || len(p.Nav) == 0 && p.Home == "" && len(p.Pages) == 0 && p.Frame == ""
}

// PhoneHome is the route a phone opens the app on: its phone home, else
// its home.
func (m Manifest) PhoneHome() string {
	if m.Phone != nil && m.Phone.Home != "" {
		return m.Phone.Home
	}
	return m.HomeRoute()
}

// PhoneNav are the bottom tabs on a phone: the phone section's, else the
// first MaxPhoneTabs items of the nav.
func (m Manifest) PhoneNav() []NavItem {
	if m.Phone != nil && len(m.Phone.Nav) > 0 {
		return m.Phone.Nav
	}
	if len(m.Nav) > MaxPhoneTabs {
		return m.Nav[:MaxPhoneTabs]
	}
	return m.Nav
}

// OnPhone is the page as a phone draws it: its prefab, replaced by the
// phone section's for its route, and the variant it picks ("" for none).
func (m Manifest) OnPhone(pg Page) (Page, string) {
	if m.Phone == nil {
		return pg, ""
	}
	for _, o := range m.Phone.Pages {
		if o.Route == pg.Route {
			if o.Prefab != "" {
				pg.Prefab = o.Prefab
			}
			return pg, o.Variant
		}
	}
	return pg, ""
}

// PhonePrefabs are the prefabs the phone section draws that the pages do
// not: its pages' overrides and its frame, by id, sorted.
func (m Manifest) PhonePrefabs() []string {
	if m.Phone == nil {
		return nil
	}
	var out []string
	for _, o := range m.Phone.Pages {
		if o.Prefab != "" && !slices.Contains(out, o.Prefab) {
			out = append(out, o.Prefab)
		}
	}
	if id, ok := strings.CutPrefix(m.Phone.Frame, "prefab."); ok && !slices.Contains(out, id) {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// phone checks the phone section against the pages.
func (c *check) phone() {
	p := c.m.Phone
	if p == nil {
		return
	}
	if len(p.Nav) > MaxPhoneTabs {
		c.add("phone.nav", fmt.Sprintf("a phone shows at most %d bottom tabs, not %d", MaxPhoneTabs, len(p.Nav)), "keep the most used pages as tabs and reach the rest from them")
	}
	for i, n := range p.Nav {
		path := fmt.Sprintf("phone.nav[%d]", i)
		if strings.TrimSpace(n.Title) == "" {
			c.add(path+".title", "a bottom tab needs a title", "")
		}
		c.plainRoute(path+".route", n.Route)
	}
	if p.Home != "" {
		c.plainRoute("phone.home", p.Home)
	}
	seen := map[string]bool{}
	for _, o := range p.Pages {
		path := "phone.pages[" + o.Route + "]"
		if seen[o.Route] {
			c.add(path+".route", fmt.Sprintf("the route %s is overridden twice", o.Route), "give each page one phone override")
			continue
		}
		seen[o.Route] = true
		i := slices.IndexFunc(c.m.Pages, func(pg Page) bool { return pg.Route == o.Route })
		if i < 0 {
			c.add(path+".route", fmt.Sprintf("there is no page at %s", o.Route), "override one of the pages' routes: "+c.routeList())
			continue
		}
		if o.Prefab == "" && o.Variant == "" {
			c.add(path, "a phone page needs a prefab or a variant", "name the prefab a phone draws, or a variant of the page's prefab")
			continue
		}
		prefab := c.m.Pages[i].Prefab
		if o.Prefab != "" {
			prefab = o.Prefab
			pf, ok := c.prefab(o.Prefab)
			if !ok {
				c.add(path+".prefab", fmt.Sprintf("there is no prefab %q", o.Prefab), "make it with prefab.create first (prefab.list lists them)")
				continue
			}
			c.owned(path+".prefab", "the prefab "+o.Prefab, pf.Owner)
			params := c.routes[o.Route]
			for _, name := range params {
				if _, ok := pf.Props[name]; !ok {
					c.add(path+".prefab", fmt.Sprintf("the prefab %s has no prop %s for the route's :%s", o.Prefab, name, name), "declare the prop with prefab.setInterface")
				}
			}
			for name, d := range pf.Props {
				if d.Required && d.Default == nil && !slices.Contains(params, name) {
					c.add(path+".prefab", fmt.Sprintf("the prefab %s needs the prop %s, which the route does not give", o.Prefab, name), "give the prop a default")
				}
			}
		}
		if o.Variant != "" {
			if pf, ok := c.prefab(prefab); ok {
				if _, ok := pf.Variants[o.Variant]; !ok {
					c.add(path+".variant", fmt.Sprintf("the prefab %s has no variant %q", prefab, o.Variant), "add it with prefab.setVariants, or name one it has")
				}
			}
		}
	}
	if p.Frame != "" {
		c.frame("phone.frame", p.Frame)
	}
}
