# Social publishing

Publishing to social networks a business posts on, for the go-to-market app's scheduled posts (forge iteration 62h).

## Built in forge 62h-2a

**The contract** (`features/social`): `social.publishing@1`, which every social network type implements, so a scheduled post publishes the same way everywhere:

| Operation | What it does |
|---|---|
| `account.check` | the account: `network`, `handle`, `name`, profile `url`, `maxLength` (characters) and `maxImages` |
| `post.create` | publishes `{key, text, images}` as the connection's account, **keyed** (`Key: "key"`: a key already used publishes nothing and gives that post); images are `{name, contentType, data (base64), alt}`; a text past `maxLength`, too many images or an image the network refuses is `invalid` |
| `post.delete` | deletes one of the account's posts by `id`; deleting one that is gone succeeds with `deleted: false` |
| `post.metrics` | `{ids}` (1 to 100) gives each post's `likes`, `reposts`, `replies`, `quotes` and, where the network tells, `impressions` and `clicks`, with `at`; a count the network does not give is left out, and posts that are gone are listed in `missing` |
| `check` | signs in (`connection.test`) |

It has no events: metrics are pulled back on a schedule (62h-2c). Go types are `social.Account`, `social.Image`, `social.Post`, `social.Metrics`.

**The Social test server** (`features/social/socialtest`): the builtin type `socialtest.network` over pretend networks in memory; connections naming the same `network` share its posts. Settings: `network`, `handle`, `name`, `maxLength` (300), `maxImages` (4). Its control contract `socialtest.control@1` has people `engage` with a post (likes, reposts, replies, quotes, impressions, clicks), `takeDown` a post as the network's moderators would, `fail` the next calls of an operation, and gives the `state` (posts newest first with who published them, their counts and whether they are gone, and pending faults). It accepts PNG, JPEG, GIF and WebP up to 1 MB, as Bluesky does. The live call `socialtest.call {connection, control, operation, args}` (one `result` event) and the live query `socialtest.state {connection}` drive it, for Forge's `forge socialtest`. Like the Messaging test server, its state lives in the process that serves the type.

**The suite** (`features/social/contracttest`): `contracttest.Run(t, call, Options{Engage, NoImages, Key})` checks that check and `account.check` sign in and give limits, a key publishes once, limits are refused as `invalid`, images attach with their descriptions, metrics grow as people engage (with `Engage`), and delete is idempotent with the post then `missing`. Every `social.publishing@1` type passes it: the test server here, Bluesky and Mastodon against their simulators in 62h-2b.
