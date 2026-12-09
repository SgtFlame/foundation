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

## Built in forge 62h-2b

**Bluesky** (`features/social/bluesky`, type `social.bluesky`): settings `handle`, `appPassword` (secret, an app password, never the account's own) and `service` (`https://bsky.social`). It signs in with `com.atproto.server.createSession` and refreshes an expired token once with `refreshSession`. `post.create`'s record key is `bluesky.TID(key)`, a valid TID made from a hash of our key, so a retry, from any process or after a restart, finds the post with `getRecord` and publishes nothing; images go up with `uploadBlob` into an `app.bsky.embed.images` embed with their descriptions, and links and hashtags get facets by UTF-8 byte offsets (`bluesky.Facets`). A post's id is its `at://` URI and its address the `bsky.app` page. `post.metrics` reads `app.bsky.feed.getPosts` 25 URIs at a time (likes, reposts, replies, quotes; no impressions or clicks). Limits: 300 characters, 4 images of at most 1,000,000 bytes. Tested against `bluesky/blueskysim`, a pretend AT Protocol server written from the XRPC references.

**Mastodon** (`features/social/mastodon`, type `social.mastodon`): settings `instance` and `accessToken` (secret, from the instance's Development settings with the read and write scopes; OAuth per instance may follow). `account.check` gives `@user@host` and the instance's limits from `/api/v2/instance`. `post.create` uploads images to `/api/v2/media` with their descriptions (waiting while one answers 202, still processing), then posts a public status with our key as the `Idempotency-Key` header, which Mastodon keeps for an hour; a link counts 23 characters (`mastodon.Length`). `post.metrics` reads each status (favourites, boosts, replies); a 404 is missing, and `post.delete`'s 404 is `deleted: false`. Tested against `mastodon/mastodonsim`, written from Mastodon's API reference.

`social.StatusError` maps a network's HTTP failure to the contract's codes (429 `rateLimited` with its `Retry-After`) and `social.CheckImages` checks images before any upload. Each type's `TestReal` runs the suite against a real account when `BLUESKY_HANDLE`/`BLUESKY_APP_PASSWORD` or `MASTODON_INSTANCE`/`MASTODON_TOKEN` are set: it publishes and deletes real posts.

## Changed in forge 62h-2c

*Images for a post* (`social.images`, `features/social/nodes`, contributed by `wiring/social.go` with the knowledge base root) reads Volume files as `post.create`'s images: `files` (`{volumeId, path}` items) and `alts` give `images` (`{name, contentType, data, alt}`, base64) or a `problem`. It checks that the run's principal may read each Volume (`docs.MayUse`), and takes PNG, JPEG, GIF and WebP up to 16 MB each. The Go to market app publishes scheduled posts with it (`documentation/GTM.md` › *Built in forge 62h-2c*).

## Built in forge 66d-1

**Account insights**: `social.publishing@1` has `account.insights {from, until}` (days, at most `social.MaxInsightDays`, 93): the days the network has counts for (`social.InsightDay`: `followers`, `reach`, `impressions`, `engagements`, `profileViews`, each left out when not given) and `unsupported`, the counts the network never gives. `social.InsightRange` checks the range for every type. Networks that keep no history give today's followers alone (`social.FollowersToday`): Bluesky from `app.bsky.actor.getProfile`'s `followersCount`, Mastodon from `verify_credentials`' `followers_count`. The Social test server gives the days scripted with its control's `insights {day, followers?, reach?, impressions?, engagements?, profileViews?}` for the connection's account. `contracttest.Run` checks the range and the shape, and with `Options.Insights` a day set at the network.

## Built in forge 66d-2

**Facebook and Instagram** (`social.meta`, `features/social/meta`): a connection is one network (settings `network` `facebook` or `instagram`, `page` the Page's id, else the first Page the person manages), signed in with Facebook Login (the `meta` OAuth provider, [Connectors.md](Connectors.md) › *Changed in forge 66d-2*). Every call reads the Page and its Page token from `/me/accounts` (once per session) and acts with the Page token.
- `account.check`: the Page (63,206 characters) or its linked Instagram professional account (2,200), 10 images each; a Page without Instagram is `invalid` for an Instagram connection, a Page the person does not manage `auth`.
- `post.create`: Facebook uploads each image as an unpublished Page photo (`alt_text_custom` its description) and attaches them to one `/feed` post. Instagram takes no post without an image (`invalid`): each image goes up as an unpublished Page photo, whose largest address Instagram fetches, then one media container (a carousel of children for several), polled on `status_code` until `FINISHED`, then `media_publish`. The Graph API has no idempotency key: the connector ledger answers a key already published, and the session remembers the keys it published.
- `post.delete`: Facebook deletes (a second delete is `deleted: false`); Instagram's API cannot delete media (`notSupported`).
- `post.metrics`: Facebook reactions, comments, shares, `post_impressions` and `post_clicks`; Instagram `like_count`, `comments_count`, `views` and `shares`. A deleted post (Graph error 100/33) is missing.
- `account.insights`: Facebook `page_follows`, `page_impressions_unique` (reach), `page_impressions`, `page_post_engagements`, `page_views_total`; Instagram `follower_count`, `reach`, `profile_views`, with `impressions` and `engagements` unsupported. A daily value's `end_time` is midnight Pacific of the next day; it counts for the UTC date twelve hours earlier.
- Errors: Graph codes 190 and 102 are `auth`, 10 and 200 to 299 (permissions) `auth`, 4, 17, 32, 613 and 80000s `rateLimited`, 100/33 `notFound`, 1, 2 and transient ones `unavailable`, other codes `invalid`.

`meta/metasim` is the pretend Graph API, written from Meta's references (the person's token for `/me/accounts`, the Page token elsewhere, unpublished photos attached once, an Instagram `image_url` it served, captions of at most 2,200, containers finished before publishing; `Engage`, `SetFollowers`, `Expire`, `Fail`). `contracttest.Options` gained `ImageRequired` (every post with an image, a bare post `invalid`) and `NoDelete` (`post.delete` `notSupported`); `social.meta` passes the suite for both networks. A real run with a test Page waits for Meta's app review and Dec 15.

## Built in forge 66d-2b

`social.ayrshare` (`features/social/ayrshare`) is LinkedIn through Ayrshare's social media API, a paid service that holds the LinkedIn sign-in (LinkedIn gives its page posting and page analytics APIs only to approved partners; the user, 2026-12-09: use a third-party API for LinkedIn even if it costs). A connection is one Ayrshare profile's LinkedIn account, a company page or a personal profile: settings `network` (`linkedin`), `profileKey` (the client's Ayrshare User Profile; the account's Primary Profile when empty) and the secret `apiKey`.

- `account.check` reads `GET /api/user`'s `displayNames` entry for LinkedIn; none linked is `auth`. Limits: 3,000 characters, 9 images of at most 5 MB.
- `post.create` uploads each image to `POST /api/media/upload` as a base64 data URI, then `POST /api/post` with `mediaUrls`, the descriptions as `linkedInOptions.altText` and the key as `idempotencyKey`, so Ayrshare refuses a second post under one key. The session and the connector ledger answer a key already published; a key Ayrshare refuses as used that neither knows is `conflict`, never a second post. A post's id is Ayrshare's post id (what delete and analytics take), its `url` LinkedIn's.
- `post.delete` is `DELETE /api/post`; Ayrshare's codes 114 (not found) and 383 (already deleted) answer `deleted: false`.
- `post.metrics` asks `POST /api/analytics/post` per post: `likeCount`, `commentCount`, `shareCount` (reposts), `impressionCount`, `clickCount`; an unknown post is missing.
- `account.insights` gives today's followers only (`social.FollowersToday`): Ayrshare gives LinkedIn's lifetime totals (`followers.totalFollowerCount` for a page, `followersCount` for a person), not counts per day.

Test against `ayrshare/ayrsharesim`, written from Ayrshare's API reference; it answers a used `idempotencyKey` with a 400 naming the key, which Ayrshare does not document, so the type reads the message. `TestReal` runs the suite against a real account with `AYRSHARE_API_KEY` (and `AYRSHARE_PROFILE_KEY`). Ayrshare reads only pages a page admin linked to it; no API reads LinkedIn pages one does not manage.
