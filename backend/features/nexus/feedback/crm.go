package feedback

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/authz"
	crmapp "github.com/SgtFlame/foundation/backend/features/crm/app"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text"
)

// A post on the CRM timeline (forge 68n-2): a note on its author's contact
// in the caller's tenant, found by the email of the author's account. The
// note is the caller's own CRM's business: nothing of it is written in the
// space's tenant, so nobody there learns whose CRM the author is in. Its id
// is made from the post's, so one post is one note.

// Ref is a record by its name.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Contact is a CRM contact the author may be.
type Contact struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Title   string `json:"title"`
	Company *Ref   `json:"company"`
	Deals   []Ref  `json:"deals"` // open ones of the contact or its company
	// MayChange is false for a colleague's contact the caller may not log on
	MayChange bool `json:"mayChange"`
}

// Poster is who wrote the post, as the caller would save them.
type Poster struct {
	Name  string `json:"name"`
	Email string `json:"email"` // empty for one with no account, or none on it
}

// Note is the activity a post became.
type Note struct {
	ID      string `json:"id"`
	Contact *Ref   `json:"contact"`
}

// CRMView is what the CRM panel shows.
type CRMView struct {
	// CRM is false when the caller's tenant does not have the CRM app
	CRM       bool      `json:"crm"`
	SpaceName string    `json:"spaceName"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	Poster    Poster    `json:"poster"`
	Contacts  []Contact `json:"contacts"`
	Note      *Note     `json:"note"`
}

// AddCRM is what AddToCRM logs.
type AddCRM struct {
	Contact string `json:"contact"` // the one with the author's email when empty, else a new one
	Deal    string `json:"deal"`
	Note    string `json:"note"`
	Name    string `json:"name"` // a new contact's; the author's when empty
}

// excerptLength is how much of a post its note quotes.
const excerptLength = 500

func noteID(post Post) string { return "fb" + id(post.Tenant) + "-" + post.ID }

func (d Deps) hasCRM(args features.ServiceArgs) bool {
	_, ok := installs.Running(args.Context(), d.Records.Projections, args.Principal.TenantID, crmapp.AppID)
	return ok
}

// crmPost is the post, for one who may also log on contacts in their own
// tenant's CRM. Only past it is the author's email read.
func (d Deps) crmPost(args features.ServiceArgs, tenant, message string) (Post, *features.ServiceResponse) {
	post, fail := d.Post(args, tenant, message)
	if fail != nil || !d.hasCRM(args) {
		return post, fail
	}
	for _, need := range []struct{ entity, action string }{{crmapp.EntityContact, "read"}, {crmapp.EntityContact, "create"}, {crmapp.EntityActivity, "create"}} {
		if !authz.Check(args.Context(), args.Principal, "record."+need.action, records.Resource(args.Principal, need.entity)).Allowed {
			return Post{}, refuse(args, http.StatusForbidden, "access_denied", "your role in the CRM does not add contacts and notes")
		}
	}
	return post, nil
}

// poster is the post's author by their account: the person who wrote it, or
// the one an outside author's account is linked to.
func (d Deps) poster(args features.ServiceArgs, post Post) (Poster, uint64) {
	user, _ := strconv.ParseUint(str(post.record["author"]), 10, 64)
	if user == 0 {
		user, _ = strconv.ParseUint(str(post.record["linkedUser"]), 10, 64)
	}
	if user == 0 || d.Person == nil {
		return Poster{Name: str(post.record["authorName"])}, 0
	}
	email, name := d.Person(args.Context(), user)
	return Poster{Name: name, Email: strings.ToLower(strings.TrimSpace(email))}, user
}

func (d Deps) spaceName(post Post) string {
	sp, _, _ := data.Get(as(post.in, features.ServicePrincipal(post.Tenant)), d.Records, nexus.EntitySpace, post.Space)
	return str(sp["name"])
}

// excerpt is the post's first words as plain text.
func excerpt(post Post) string {
	body := str(post.record["bodyText"])
	if body == "" {
		body = str(post.record["text"])
	}
	return text.Plain(body, excerptLength)
}

func (d Deps) contacts(args features.ServiceArgs, email string) []data.Record {
	if email == "" {
		return nil
	}
	return d.find(args, crmapp.EntityContact, map[string]any{"email": email})
}

func (d Deps) contact(args features.ServiceArgs, r data.Record) Contact {
	c := Contact{ID: str(r[data.MetaID]), Name: str(r["name"]), Email: str(r["email"]), Title: str(r["title"]), Deals: []Ref{},
		MayChange: d.may(args, "update", crmapp.EntityContact, r)}
	either := []data.Filter{{Field: "contacts", Op: "contains", Value: raw(c.ID)}}
	if co := d.read(args, crmapp.EntityCompany, str(r["company"])); co != nil {
		c.Company = &Ref{ID: str(co[data.MetaID]), Name: str(co["name"])}
		either = append(either, data.Filter{Field: "company", Op: "eq", Value: raw(c.Company.ID)})
	}
	if !authz.Check(args.Context(), args.Principal, "record.read", records.Resource(args.Principal, crmapp.EntityDeal)).Allowed {
		return c
	}
	res, err := data.Find(args, d.Records, data.Query{Entity: crmapp.EntityDeal, Filter: &data.Filter{Or: either}, Limit: 50})
	if err != nil {
		log.Warn(args.Context(), "cannot read a contact's deals: %v", err)
	}
	for _, deal := range res.Records {
		st := d.read(args, crmapp.EntityStage, str(deal["stage"]))
		if cat := str(st["category"]); cat == "" || cat == "open" {
			c.Deals = append(c.Deals, Ref{ID: str(deal[data.MetaID]), Name: str(deal["name"])})
		}
	}
	return c
}

// note is the post's activity in the caller's CRM, or nil.
func (d Deps) note(args features.ServiceArgs, post Post) *Note {
	r := d.read(args, crmapp.EntityActivity, noteID(post))
	if r == nil {
		return nil
	}
	n := &Note{ID: noteID(post)}
	if c := d.read(args, crmapp.EntityContact, str(r["contact"])); c != nil {
		n.Contact = &Ref{ID: str(c[data.MetaID]), Name: str(c["name"])}
	}
	return n
}

// CRMLook is what the CRM panel shows for a post: its author, the contacts
// with their email, and the note when there is one.
func (d Deps) CRMLook(args features.ServiceArgs, tenant, message string) (CRMView, *features.ServiceResponse) {
	post, fail := d.crmPost(args, tenant, message)
	if fail != nil {
		return CRMView{}, fail
	}
	v := CRMView{SpaceName: d.spaceName(post), Title: post.Title, Excerpt: excerpt(post), Contacts: []Contact{}}
	if v.CRM = d.hasCRM(args); !v.CRM {
		return v, nil
	}
	v.Poster, _ = d.poster(args, post)
	v.Note = d.note(args, post)
	for _, r := range d.contacts(args, v.Poster.Email) {
		v.Contacts = append(v.Contacts, d.contact(args, r))
	}
	return v, nil
}

// AddToCRM logs the post as a note on its author's contact, as the caller,
// and makes the contact when the CRM has none with their email. A post
// logged already gives the note there is. No consent to marketing is
// recorded: writing in a space is not agreeing to email.
func (d Deps) AddToCRM(args features.ServiceArgs, tenant, message string, a AddCRM) (Note, *features.ServiceResponse) {
	post, fail := d.crmPost(args, tenant, message)
	if fail != nil {
		return Note{}, fail
	}
	if !d.hasCRM(args) {
		return Note{}, refuse(args, http.StatusConflict, "no_crm", "install the CRM first")
	}
	own := args.Principal.TenantID
	d.settle(args.Context(), own)
	if n := d.note(args, post); n != nil {
		return *n, nil
	}
	who, user := d.poster(args, post)
	var c data.Record
	if a.Contact != "" {
		if c = d.read(args, crmapp.EntityContact, a.Contact); c == nil {
			return Note{}, refuse(args, http.StatusNotFound, "no_contact", "there is no such contact")
		}
	} else {
		if who.Email == "" {
			return Note{}, refuse(args, http.StatusConflict, "no_email", "whoever wrote this has no email address here, so they cannot be found in the CRM or added to it")
		}
		if c, fail = d.contactOf(args, post, who, user, a.Name); fail != nil {
			return Note{}, fail
		}
	}
	if !d.may(args, "update", crmapp.EntityContact, c) {
		return Note{}, refuse(args, http.StatusForbidden, "access_denied", "%s is a colleague's contact; ask them to add this", str(c["name"]))
	}
	if a.Deal != "" && d.read(args, crmapp.EntityDeal, a.Deal) == nil {
		return Note{}, refuse(args, http.StatusNotFound, "no_deal", "there is no such deal")
	}
	values := map[string]any{"type": "note", "subject": post.Title, "body": noteBody(excerpt(post), a.Note), "contact": str(c[data.MetaID]), "done": true,
		"at": post.record[data.MetaCreatedAt], "owner": id(args.Principal.UserID),
		"source": map[string]any{"link": post.Link(), "title": post.Title, "kind": "nexus"}}
	if co := str(c["company"]); co != "" {
		values["company"] = co
	}
	if a.Deal != "" {
		values["deal"] = a.Deal
	}
	fail = d.send(args, "record.create", noteID(post), map[string]any{"entity": crmapp.EntityActivity, "values": values})
	d.settle(args.Context(), own)
	n := d.note(args, post) // when it was refused, a press at the same moment may have made it
	if n == nil {
		if fail == nil {
			fail = refuse(args, http.StatusServiceUnavailable, "not_ready", "the note is still being saved; look again in a moment")
		}
		return Note{}, fail
	}
	return *n, nil
}

// contactOf is the contact with the author's email, made when there is
// none. Its id is made from the author's account, so two presses make one.
func (d Deps) contactOf(args features.ServiceArgs, post Post, who Poster, user uint64, name string) (data.Record, *features.ServiceResponse) {
	one := func() (data.Record, *features.ServiceResponse) {
		found := d.contacts(args, who.Email)
		// The ones the caller may log on, when there are several
		if len(found) > 1 {
			if !slices.ContainsFunc(found, func(r data.Record) bool { return d.may(args, "update", crmapp.EntityContact, r) }) {
				return nil, refuse(args, http.StatusForbidden, "access_denied", "their contacts are your colleagues'; ask one of them to add this")
			}
			found = slices.DeleteFunc(found, func(r data.Record) bool { return !d.may(args, "update", crmapp.EntityContact, r) })
		}
		if len(found) > 1 {
			return nil, refuse(args, http.StatusConflict, "several_contacts", "several contacts have this email address; choose one")
		}
		if len(found) == 0 {
			return nil, nil
		}
		return found[0], nil
	}
	if r, fail := one(); r != nil || fail != nil {
		return r, fail
	}
	if name = strings.TrimSpace(name); name == "" {
		name = who.Name
	}
	if name == "" {
		name = who.Email
	}
	source := "Feedback"
	if sp := d.spaceName(post); sp != "" {
		source += " in " + sp
	}
	key := "fbc" + id(user)
	for n := 2; n < 20; n++ {
		had := d.read(args, crmapp.EntityContact, key)
		if had == nil {
			break
		}
		if strings.EqualFold(str(had["email"]), who.Email) {
			return had, nil // made by a press at the same moment, since the look above
		}
		key = "fbc" + id(user) + "-" + strconv.Itoa(n) // made before, and given another address since
	}
	fail := d.send(args, "record.create", key, map[string]any{"entity": crmapp.EntityContact, "values": map[string]any{
		"name": name, "email": who.Email, "source": source, "owner": id(args.Principal.UserID)}})
	d.settle(args.Context(), args.Principal.TenantID)
	r, more := one()
	if r != nil || more != nil {
		return r, more
	}
	if fail == nil {
		fail = refuse(args, http.StatusServiceUnavailable, "not_ready", "the contact is still being saved; look again in a moment")
	}
	return nil, fail
}

var markdownMarks = regexp.MustCompile("[\\\\`*_\\[\\]<>!#|~]")

// noteBody is the note's Markdown: the post quoted as the plain words it is
// (what a stranger wrote draws no image and hides no link in the CRM), and
// what the caller added.
func noteBody(quote, note string) string {
	out := ""
	if quote != "" {
		out = "> " + markdownMarks.ReplaceAllString(quote, `\$0`)
	}
	if note = strings.TrimSpace(note); note != "" {
		if out != "" {
			out += "\n\n"
		}
		out += note
	}
	return out
}

func decode[T any](args json.RawMessage) T {
	var v T
	_ = json.Unmarshal(args, &v)
	return v
}
