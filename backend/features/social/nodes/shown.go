package socialnodes

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
)

// ShownID is the Posts as shown node's type id (forge 66c-4).
const ShownID = "social.postsShown"

// ShownPost is a post as an approval shows it: its text for its network and
// its images, each with its fingerprint when the asker could read it.
type ShownPost struct {
	Post    string       `json:"post"`
	Network string       `json:"network"`
	Text    string       `json:"text"`
	Images  []ShownImage `json:"images"`
}

// ShownImage is one of a shown post's images.
type ShownImage struct {
	docs.File
	Name string `json:"name"`
	Alt  string `json:"alt"`
	Hash string `json:"hash"`
}

// Same tells whether q is what p showed. An image whose fingerprint is not
// known on one side, since its reader may not read the Volume, is compared
// by its place alone.
func (p ShownPost) Same(q ShownPost) bool {
	if p.Network != q.Network || p.Text != q.Text || len(p.Images) != len(q.Images) {
		return false
	}
	for i, a := range p.Images {
		b := q.Images[i]
		if a.File != b.File || a.Alt != b.Alt || (a.Hash != "" && b.Hash != "" && a.Hash != b.Hash) {
			return false
		}
	}
	return true
}

type postRecord struct {
	ID      string      `json:"_id"`
	Network string      `json:"network"`
	Text    string      `json:"text"`
	Images  []docs.File `json:"images"`
	Alts    []string    `json:"alts"`
}

type requestRecord struct {
	ID    string      `json:"_id"`
	Posts []ShownPost `json:"posts"`
}

// difference is how a request's posts differ from the posts now.
type difference struct {
	// Changed are the posts shown that read or look otherwise now, Added
	// those the request never showed. A post since removed is neither.
	Changed []string `json:"changed"`
	Added   []string `json:"added"`
}

func contributeShown(reg *extensions.Registry, root func() string) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ShownID, Source: source, Order: 968}, Title: "Posts as shown", Category: "Social",
		Description: "Turns social posts (gtmSocialPost records) into what an approver is shown, {post, network, text, images: [{volumeId, path, name, alt, hash}]}, each image fingerprinted by its content as the run's principal reads it (an empty hash, and a problem, when they cannot). Given requests that hold such posts, it also tells how the posts now differ from what each request showed.",
		Example:     "The posts of a content item, into an approval request's posts when it is asked, and compared with them before a post publishes",
		Tags:        []string{"social", "approval", "preview", "images"},
		Kinds:       []string{livenodes.KindCommand, livenodes.KindAction, livenodes.KindTrigger, livenodes.KindQuery, cognition.KindFunction, cognition.KindAgent},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "posts", Name: "Posts", Type: "json", Optional: true, Description: "The gtmSocialPost records, in the order to show them"},
				{ID: "requests", Name: "Requests", Type: "json", Optional: true, Description: "Approval requests ({_id, posts}) to compare with the posts; one that holds no posts, asked before they were kept, is left out"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("shown", "Shown", "json", "The posts as shown, [{post, network, text, images}]"),
				cognition.DataPin("differs", "Differs", "json", "By request id, {changed: the ids of posts shown that are not the same now, added: the ids of posts it never showed}"),
				cognition.DataPin("problem", "Problem", "string", "Why an image cannot be read, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var records []postRecord
			var requests []requestRecord
			if err := decode(in["posts"], &records); err != nil {
				return nil, "", fmt.Errorf("the posts are not gtmSocialPost records: %w", err)
			}
			if err := decode(in["requests"], &requests); err != nil {
				return nil, "", fmt.Errorf("the requests are not approval requests: %w", err)
			}
			base := ""
			if root != nil {
				base = root()
			}
			problem := ""
			shown := make([]ShownPost, 0, len(records))
			for _, r := range records {
				p := ShownPost{Post: r.ID, Network: r.Network, Text: r.Text, Images: []ShownImage{}}
				for i, f := range r.Images {
					im := ShownImage{File: f, Name: path.Base(f.Path)}
					if i < len(r.Alts) {
						im.Alt = strings.TrimSpace(r.Alts[i])
					}
					if read, err := ReadImage(x.Context(), base, x.Principal, f); err == nil {
						im.Hash = read.Hash()
					} else if problem == "" {
						problem = fmt.Sprintf("image %d%s", i+1, err)
					}
					p.Images = append(p.Images, im)
				}
				shown = append(shown, p)
			}
			differs := map[string]difference{}
			for _, q := range requests {
				if q.Posts == nil {
					continue
				}
				d := difference{Changed: []string{}, Added: []string{}}
				for _, now := range shown {
					was := -1
					for i := range q.Posts {
						if q.Posts[i].Post == now.Post {
							was = i
						}
					}
					if was < 0 {
						d.Added = append(d.Added, now.Post)
					} else if !q.Posts[was].Same(now) {
						d.Changed = append(d.Changed, now.Post)
					}
				}
				differs[q.ID] = d
			}
			return cognition.Values{"shown": plain(shown), "differs": plain(differs), "problem": problem}, "", nil
		},
	})
}

func decode(v any, into any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// plain is v as JSON values, as expressions read them.
func plain(v any) any {
	raw, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}
