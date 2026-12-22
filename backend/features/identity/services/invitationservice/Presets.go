package invitationservice

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Pin is a favorite put in the main menu of the invited person's Default
// workspace: a workspace.Favorite.
type Pin struct {
	Link  string `json:"link"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
}

// MaxPins is the most favorites a workspace holds.
const MaxPins = 100

// AppPin pins an application by the main menu's entry for it, which shows
// once it is installed.
func AppPin(app, title string) Pin { return Pin{Link: "command:open-app-" + app, Title: title} }

// Check says what is wrong with the pin, as workspace.favorite would.
func (p Pin) Check() error {
	kind, rest, _ := strings.Cut(p.Link, ":")
	switch {
	case (kind != "command" && kind != "view" && kind != "workbench") || rest == "" || len(p.Link) > 500:
		return fmt.Errorf("a pin's link is command:<id>, view:<id>/<place> or a workbench: link")
	case strings.TrimSpace(p.Title) == "" || utf8.RuneCountInString(p.Title) > 200 || len(p.Icon) > 60:
		return fmt.Errorf("a pin needs a title of at most 200 characters")
	}
	return nil
}

// Plan is what an invitation's setup does to its tenant.
type Plan struct {
	Install []string `json:"install"`
	Offer   []string `json:"offer"`
	Pins    []Pin    `json:"pins"`
}

// Preset fills the invitation form for a kind of tenant (forge 88g): the
// inviter changes what they like before sending. Its applications are ids
// of the catalog's; those the deployment lacks are left out.
type Preset struct {
	extensions.Descriptor
	Title       string
	Description string
	Plan
	// FirstStep is a sentence for the email and the accept page: what to
	// do first.
	FirstStep string
}

// Presets is the point presets are registered on.
var Presets = extensions.NewPoint[Preset]("identity.invitePreset", "Kinds of tenant an invitation can set up: the applications installed and offered, and the favorites pinned")
