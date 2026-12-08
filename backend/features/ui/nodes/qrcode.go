package uinodes

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/ui/qrcode"
)

// QRCodeID is QR code's node type id (forge 45e-2).
const QRCodeID = "ui.qrCode"

// contributeQRCode registers QR code.
func contributeQRCode(reg *extensions.Registry) {
	node(reg, 345, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: QRCodeID}, Title: "QR code", Category: "Data",
		Kinds:       []string{KindHandler, KindPrefab, cognition.KindFunction, cognition.KindAgent, "server.action", "app.trigger"},
		Description: "Draws text (a link, usually) as a QR code: an SVG and the same as a data: URL, which an image shows, Download saves as a file and an email can attach. Black on white with the standard quiet zone, so phones read it from a screen or paper. The error correction level is how much of the code may be covered or damaged and still read: L 7%, M 15% (the default), Q 25%, H 30%.",
		Example:     "QR code of the form's share link, shown in the Share dialog with a button to download it",
		Examples:    cognition.ConfigExample(QRCodeID, `{"level":"M"}`),
		Tags:        []string{"qr", "qr code", "barcode", "share", "link", "svg", "image"},
		Config:      json.RawMessage(`{"type":"object","properties":{"level":{"type":"string","enum":["","L","M","Q","H"],"title":"Error correction","description":"M when left empty"}}}`),
		Pins: cognition.Pins{
			In: []cognition.Pin{{ID: "text", Name: "Text", Type: "string", Description: "What the code holds, such as a link"}},
			Out: []cognition.Pin{
				cognition.DataPin("svg", "SVG", "string", "The code as SVG markup"),
				cognition.DataPin("url", "URL", "string", "The SVG as a data:image/svg+xml;base64 URL, for an image or Download"),
				cognition.DataPin("size", "Size", "number", "Modules on a side, without the quiet zone"),
				cognition.DataPin("error", "Error", "string", "Why no code was drawn (empty or too long text); empty when drawn"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var c struct{ Level string }
			if err := x.Config(&c); err != nil {
				return nil, "", err
			}
			out := cognition.Values{"svg": "", "url": "", "size": 0, "error": ""}
			text := str(in, "text", "")
			if text == "" {
				out["error"] = "there is no text to draw"
				return out, "", nil
			}
			svg, size, err := qrcode.SVG(text, c.Level)
			if err != nil {
				out["error"] = "the text is too long for a QR code"
				return out, "", nil
			}
			out["svg"], out["size"] = svg, size
			out["url"] = qrcode.DataURL(svg)
			return out, "", nil
		},
	})
}
