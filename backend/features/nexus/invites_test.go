package nexus_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/nexus/invites"
)

// Forge 68c-1: invites. The space's owner and moderators invite people
// by email (personal, mailed a join link, used once) or by an open link
// and code; moderators invite viewers and writers, only the owner
// moderators, and moderators are never invited by link; tokens and codes
// are unique; revoke stops an invite.
func TestInvites(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "iv", map[string]any{"name": "Beta testers", "private": true})
	s.ok(ana, "space.addMember", "iv", map[string]any{"user": fmt.Sprint(bo), "role": "moderator"})
	s.ok(ana, "space.addMember", "iv", map[string]any{"user": fmt.Sprint(cy), "role": "writer"})
	until(t, "Bo moderates", func() bool { return s.get(bo, nexus.EntitySpace, "iv") != nil })
	until(t, "Cy writes", func() bool { return s.get(cy, nexus.EntitySpace, "iv") != nil })

	// Who may invite, and what
	s.refused(cy, "invite.create", "iv", map[string]any{"email": "guest@outside.org"}, "does not let you invite people")
	s.refused(bo, "invite.create", "iv", map[string]any{"email": "guest@outside.org", "role": "moderator"}, "may not give the role moderator")
	s.refused(ana, "invite.create", "iv", map[string]any{"kind": "open", "role": "moderator"}, "never invited by link")
	s.refused(ana, "invite.create", "iv", map[string]any{"kind": "personal", "email": "not an address"}, "needs an email address")
	s.refused(ana, "invite.create", "iv", map[string]any{"kind": "open", "days": 400}, "1 to 365 days")
	s.refused(ana, "invite.create", "iv", map[string]any{"kind": "open", "domains": []string{"not a domain"}}, "looks like example.com")
	s.refused(ana, "invite.create", "iv", map[string]any{"role": "owner"}, "viewer or writer")

	// A personal invite from a moderator: a writer by default, mailed a link
	s.ok(bo, "invite.create", "iv", map[string]any{"email": " Guest@Outside.org "})
	var personal map[string]string
	until(t, "the invite mailed", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "iv"}) {
			if str(r, "kind") == "personal" && str(r, "status") == "sent" {
				personal = map[string]string{"id": str(r, "_id"), "token": str(r, "token"), "email": str(r, "email"), "role": str(r, "role"), "maxUses": str(r, "maxUses"), "code": str(r, "code"), "expiresAt": str(r, "expiresAt")}
				return true
			}
		}
		return false
	})
	if personal["email"] != "guest@outside.org" || personal["role"] != "writer" || personal["maxUses"] != "1" || personal["code"] != "" || personal["expiresAt"] == "" {
		t.Fatalf("the personal invite: %v", personal)
	}
	if !strings.HasPrefix(personal["token"], "i1_") || len(personal["token"]) != len("i1_")+43 {
		t.Fatalf("its token: %q", personal["token"])
	}
	mails := s.mail.all()
	if len(mails) != 1 || mails[0].Mail.To != "guest@outside.org" || mails[0].Connection != "" {
		t.Fatalf("mailed: %+v", mails)
	}
	if body := mails[0].Mail.Body; !strings.Contains(body, "https://chat.example.com/join/"+personal["token"]) || !strings.Contains(body, "Beta testers (Acme)") || !strings.Contains(body, fmt.Sprint("User ", bo, " invited you")) {
		t.Fatalf("the mail: %s", body)
	}

	// The owner invites a moderator by email
	s.ok(ana, "invite.create", "iv", map[string]any{"email": "helper@outside.org", "role": "moderator"})

	// Open invites: a code each, unique, the defaults as proposed
	s.ok(bo, "invite.create", "iv", map[string]any{"kind": "open", "domains": []string{"@School.edu"}, "approval": true})
	s.ok(bo, "invite.create", "iv", map[string]any{})
	var open []map[string]string
	until(t, "two open invites", func() bool {
		open = nil
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "iv"}) {
			if str(r, "kind") == "open" {
				open = append(open, map[string]string{"id": str(r, "_id"), "code": str(r, "code"), "token": str(r, "token"), "maxUses": str(r, "maxUses"), "status": str(r, "status"), "domains": string(r["domains"]), "approval": str(r, "approval")})
			}
		}
		return len(open) == 2
	})
	tokens := map[string]bool{personal["token"]: true}
	for _, o := range open {
		if len(o["code"]) != invites.CodeLength || strings.Trim(o["code"], invites.Alphabet) != "" || o["maxUses"] != "100" || o["status"] != "open" {
			t.Fatalf("an open invite: %v", o)
		}
		target, ok, err := invites.Lookup(t.Context(), s.srv.JS(), strings.ToLower(o["code"][:4])+"-"+o["code"][4:])
		if err != nil || !ok || target.Invite != o["id"] || target.Tenant != 1 {
			t.Fatalf("looking up %s: %+v %v %v", o["code"], target, ok, err)
		}
		tokens[o["token"]] = true
	}
	if open[0]["code"] == open[1]["code"] || len(tokens) != 3 {
		t.Fatalf("codes or tokens repeat: %v", open)
	}
	if len(s.mail.all()) != 2 {
		t.Fatalf("open invites mail no one: %+v", s.mail.all())
	}

	// Who sees invites: the space's moderators and whoever made one
	if len(s.find(cy, nexus.EntityInvite, map[string]any{"space": "iv"})) != 0 {
		t.Fatal("Cy, a writer, sees the space's invites")
	}
	if n := len(s.find(bo, nexus.EntityInvite, map[string]any{"space": "iv"})); n != 4 {
		t.Fatalf("Bo sees %d invites", n)
	}

	// Revoke: the makers and the moderators; others are told there is none
	s.refused(cy, "invite.revoke", personal["id"], nil, "there is no invite")
	s.ok(ana, "invite.revoke", personal["id"], nil)
	if str(s.get(ana, nexus.EntityInvite, personal["id"]), "revoked") != "true" {
		t.Fatal("not revoked")
	}
	s.ok(ana, "invite.revoke", personal["id"], nil) // again: nothing to do

	// Records are written only by the invite commands
	s.refused(bo, "invite.revoke", "none", nil, "there is no invite")
	res := s.raw(ana, "record.update", personal["id"], map[string]any{"entity": nexus.EntityInvite, "set": map[string]any{"revoked": false}})
	if res.Common.Code < 300 {
		t.Fatal("an invite was changed by record.update")
	}
}

// Forge 68c-1: an invite to a member of the tenant adds them to the space
// at once, with the invite's role and no mail; the membership names the
// invite.
func TestJoinMember(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "jm", map[string]any{"name": "Training", "private": true})
	s.ok(ana, "invite.create", "jm", map[string]any{"email": "Cy@Example.com", "role": "viewer"})
	until(t, "Cy added", func() bool { return s.get(cy, nexus.EntitySpace, "jm") != nil })
	m := s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("jm-", cy))
	if str(m, "role") != "viewer" || str(m, "invite") == "" {
		t.Fatalf("Cy's membership: %s", m)
	}
	until(t, "Cy in general", func() bool { return s.get(cy, nexus.EntityChannel, "jm-general") != nil })
	s.refused(cy, "message.post", "m-cy", map[string]any{"channel": "jm-general", "text": "hi"}, "does not let you start messages")
	inv := s.get(ana, nexus.EntityInvite, str(m, "invite"))
	if str(inv, "status") != "added" || str(inv, "member") != fmt.Sprint(cy) {
		t.Fatalf("the invite: %s", inv)
	}
	if len(s.mail.all()) != 0 {
		t.Fatalf("a member was mailed: %+v", s.mail.all())
	}

	// A moderator invited by the owner moderates
	s.ok(ana, "invite.create", "jm", map[string]any{"email": "bo@example.com", "role": "moderator"})
	until(t, "Bo moderates", func() bool {
		return str(s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("jm-", bo)), "role") == "moderator" && s.do(bo, "space.addMember", "jm", map[string]any{"user": fmt.Sprint(dee), "role": "viewer"}).Common.Code < 300
	})
}

// Forge 68c-1: Block this email. A moderator blocks an address in the
// tenant; no personal invite is mailed to it; the block is removed by its
// space's moderators.
func TestBlock(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "bl", map[string]any{"name": "Community"})
	s.ok(ana, "space.create", "b2", map[string]any{"name": "Other"})
	s.ok(cy, "space.join", "bl", map[string]any{})
	s.refused(cy, "block.create", "bl", map[string]any{"email": "spam@bad.org"}, "does not let you block")
	s.refused(ana, "block.create", "bl", map[string]any{"email": "nope"}, "name the email address")
	s.ok(ana, "block.create", "bl", map[string]any{"email": "Spam@Bad.org", "reason": "spam"})
	blocks := s.find(ana, nexus.EntityBlock, map[string]any{"email": "spam@bad.org"})
	if len(blocks) != 1 || str(blocks[0], "space") != "bl" {
		t.Fatalf("blocks: %v", blocks)
	}
	if len(s.find(cy, nexus.EntityBlock, map[string]any{"email": "spam@bad.org"})) != 0 {
		t.Fatal("Cy sees the block")
	}

	// It holds in another space too: the invite is made but never mailed
	s.ok(ana, "invite.create", "b2", map[string]any{"email": "spam@bad.org"})
	until(t, "the invite refused", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "b2"}) {
			if str(r, "status") == "failed" && strings.Contains(str(r, "error"), "blocked") {
				return true
			}
		}
		return false
	})
	if len(s.mail.all()) != 0 {
		t.Fatalf("a blocked address was mailed: %+v", s.mail.all())
	}

	// Removing it
	id := str(blocks[0], "_id")
	s.refused(cy, "block.remove", id, nil, "there is no block")
	s.ok(ana, "block.remove", id, nil)
	if s.get(ana, nexus.EntityBlock, id) != nil {
		t.Fatal("the block stayed")
	}
	s.ok(ana, "invite.create", "b2", map[string]any{"email": "spam@bad.org"})
	until(t, "mailed once unblocked", func() bool { return len(s.mail.all()) == 1 })
}

// Forge 68c-1: a personal invite whose mail fails says why.
func TestInviteMailFails(t *testing.T) {
	s := newStack(t)
	s.mail.mu.Lock()
	s.mail.fail = fmt.Errorf("no sender is set")
	s.mail.mu.Unlock()
	s.ok(ana, "space.create", "mf", map[string]any{"name": "Beta"})
	s.ok(ana, "invite.create", "mf", map[string]any{"email": "guest@outside.org"})
	until(t, "the invite failed", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "mf"}) {
			return str(r, "status") == "failed" && strings.Contains(str(r, "error"), "no sender is set")
		}
		return false
	})
}
