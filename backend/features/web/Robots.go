package web

import (
	"bufio"
	"bytes"
	"strings"
)

// Robots is what a site's robots.txt says to our user agent: the rules of
// the group naming it (AxiomResearch), else of the group for every agent,
// and the sitemaps it lists. It is a few lines of plain text read with
// size and line caps, so it is read in the server's process.
type Robots struct {
	Rules    []RobotsRule `json:"rules,omitempty"`
	Sitemaps []string     `json:"sitemaps,omitempty"`
	// DenyAll is set when the site refused robots.txt itself (401, 403)
	// or failed (5xx): nothing is read until it answers.
	DenyAll bool `json:"denyAll,omitempty"`
	// Delay is the site's Crawl-delay in seconds, at most 30.
	Delay float64 `json:"delay,omitempty"`
}

// RobotsRule is one Allow or Disallow line.
type RobotsRule struct {
	Allow bool   `json:"allow"`
	Path  string `json:"path"`
}

// ParseRobots reads robots.txt for agent (matched case-insensitively by
// its name before any slash).
func ParseRobots(raw []byte, agent string) Robots {
	if len(raw) > 512<<10 {
		raw = raw[:512<<10]
	}
	agent = strings.ToLower(agent)
	if i := strings.IndexByte(agent, '/'); i >= 0 {
		agent = agent[:i]
	}
	type group struct {
		agents []string
		rules  []RobotsRule
		delay  float64
	}
	var groups []*group
	var cur *group
	var sitemaps []string
	lastWasAgent := false
	s := bufio.NewScanner(bytes.NewReader(raw))
	s.Buffer(make([]byte, 0, 4096), 16<<10)
	for lines := 0; s.Scan() && lines < 5000; lines++ {
		line := s.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if cur == nil || !lastWasAgent {
				cur = &group{}
				groups = append(groups, cur)
			}
			cur.agents = append(cur.agents, strings.ToLower(value))
			lastWasAgent = true
			continue
		case "allow", "disallow":
			if cur != nil && len(cur.rules) < 1000 {
				if value != "" || key == "allow" {
					cur.rules = append(cur.rules, RobotsRule{Allow: key == "allow", Path: value})
				}
			}
		case "crawl-delay":
			if cur != nil {
				var d float64
				for _, c := range value {
					if c >= '0' && c <= '9' {
						d = d*10 + float64(c-'0')
					} else {
						break
					}
				}
				cur.delay = min(d, 30)
			}
		case "sitemap":
			if len(sitemaps) < 20 && value != "" {
				sitemaps = append(sitemaps, value)
			}
		}
		lastWasAgent = false
	}
	var mine, any *group
	for _, g := range groups {
		for _, a := range g.agents {
			if a == "*" && any == nil {
				any = g
			} else if a != "*" && strings.HasPrefix(agent, a) && mine == nil {
				mine = g
			}
		}
	}
	r := Robots{Sitemaps: sitemaps}
	if mine == nil {
		mine = any
	}
	if mine != nil {
		r.Rules, r.Delay = mine.rules, mine.delay
	}
	return r
}

// Allows tells whether a path (with its query) may be read: the longest
// matching rule wins, Allow over Disallow on a tie, and no rule allows.
func (r Robots) Allows(path string) bool {
	if r.DenyAll {
		return false
	}
	if path == "" {
		path = "/"
	}
	if path == "/robots.txt" {
		return true
	}
	best, allow := -1, true
	for _, rule := range r.Rules {
		if n := matchLen(rule.Path, path); n >= 0 && (n > best || n == best && rule.Allow) {
			best, allow = n, rule.Allow
		}
	}
	return allow
}

// matchLen is the length of pattern when it matches the start of path
// (with * for any run and a final $ for the end), else -1.
func matchLen(pattern, path string) int {
	if pattern == "" {
		return -1
	}
	anchored := strings.HasSuffix(pattern, "$")
	p := strings.TrimSuffix(pattern, "$")
	parts := strings.Split(p, "*")
	pos := 0
	for i, part := range parts {
		if i == 0 {
			if !strings.HasPrefix(path, part) {
				return -1
			}
			pos = len(part)
			continue
		}
		j := strings.Index(path[pos:], part)
		if j < 0 {
			return -1
		}
		pos += j + len(part)
	}
	if anchored && pos != len(path) {
		if len(parts) > 1 && strings.HasSuffix(path, parts[len(parts)-1]) {
			return len(pattern)
		}
		return -1
	}
	return len(pattern)
}
