package textnodes

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text"
)

// ReplyID is the Reply text node (forge 60c).
const ReplyID = "text.reply"

func contributeReply(reg *extensions.Registry) {
	out := cognition.Pins{
		In: []cognition.Pin{{ID: "text", Name: "Text", Type: "string", Optional: true, Description: "An email's plain text; empty when unconnected"}},
		Out: []cognition.Pin{
			cognition.DataPin("markdown", "Written", "string", "What the writer wrote, as Markdown that reads as it was typed"),
			cognition.DataPin("quoted", "Quoted", "string", "The earlier messages quoted below it, as plain text; empty when there are none"),
			cognition.DataPin("whole", "Whole", "string", "The whole text as Markdown, the quoted messages too, for one that was forwarded")},
	}
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ReplyID, Source: source, Order: 493}, Title: "Reply text", Category: "Text",
		Description: "An email's plain text without the earlier messages its writer's mail program quoted below (On … wrote:, Original Message, a From and Sent block, lines starting with >), as Markdown: nothing typed in it becomes a heading, a list, an image or a tag, and line breaks stay. Answers written between quoted lines, and a text that is only a quote, are kept whole.",
		Example:     "Reply text of a mail message's text, as the message a support ticket keeps",
		Tags:        []string{"email", "reply", "quote", "plain", "markdown", "text"},
		Config:      json.RawMessage(`{"type":"object"}`),
		Sample:      cognition.Values{"markdown": "Thanks, that worked.", "quoted": "On Tue, Support wrote:\n> Try again", "whole": "Thanks, that worked."},
		Pins:        out,
		Run: func(_ *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			s, _ := cognition.Get[string](in, "text")
			written, quoted := text.Reply(s)
			return cognition.Values{"markdown": text.FromPlain(written), "quoted": quoted, "whole": text.FromPlain(s)}, "", nil
		},
	})
}
