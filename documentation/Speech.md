# Speech

Text to speech for narrated help, guided lessons first (forge 170k-4). Narration is written in Axiom's own markup, never as SSML; a renderer turns it into a provider's SSML, and providers sit behind one connector contract.

## Built in forge 170k-4

### Narration markup and the SSML renderer

`features/text/ssml` holds the narration model and the only code that writes SSML:

- A `Narration` is a list of `Segment`s (`{id, style?, spans}`), one clip each. A `Span` is text with optional marks (`emphasis` `strong|moderate|reduced`, `rate`, `pitch`, `volume` as percentages from -50 to 100, `sayAs` (`characters`, `cardinal`, `ordinal`, `date`, `time`, `telephone`), `alias`, `phoneme` in IPA) or a pause (`breakMs`, at most 5000).
- `Check` names problems by path (`segments.0.spans.2.rate`), with at most 100 segments of 2000 characters.
- `Render(segment, voice, dialect, lexicon)` escapes every text, refuses a bad voice id or language, and nests prosody, emphasis and sub/phoneme/say-as. In the `azure` dialect it adds `mstts:express-as` only when the voice lists the style. Lexicon words (`[{word, say}]`) become `<sub alias>` wherever they appear.
- `Hash(rendered, voice, type, format)` names a clip by what it says, so an unchanged segment keeps its clip.
- `Parse` reads narration JSON, `FromText` makes plain text into one segment per paragraph, `Sentences` splits text, `PlainText` and `Characters` give what is said (an alias counts as said, as providers bill).

The golden test `ssml_test.go` (`testdata/narration.json` to `narration.ssml`, `-update` after a deliberate change) pins the output.

### The contract `speech.synthesize@1`

`features/speech` holds the contract:

- `synthesize {segment, voice, format?, lexicon?, key, name?}` is keyed by `key`. It stores the clip in the tenant's file store as a file the caller uploaded, and returns `{file, durationMs, characters, voice, provider, hash, spokenAt, request}`. Formats are `mp3`, `opus` and `wav`, and the type's own is used when none is given.
- `voices {language?}` lists `{id, name, language, gender, styles}`; `en` matches every `en-*`.
- `check` tests the connection.

Types share `speech.Prepare` (check, find the voice: `notFound`; the format: `notSupported`; render; hash) and `speech.Store`. Every type passes `speech/contracttest.Run`.

`speech.Synthesize(args, deps, connection, a)` calls through the connector bus as the caller, on the tenant's first usable `speech.synthesize@1` connection when none is named (`wiring/speech.go`). When there is none, it refuses with `refused`: text to speech is off. It charges usage under the feature `speech`, at the type's `speech.Profile` price per character. Each call carries a new `request`, so a retry the ledger answers (same key, an earlier request) is not charged again. `speech.ListVoices` lists a connection's voices.

The *Synthesize speech* node (`speech.synthesize`, External, with a sample) takes a segment (or a plain string), voice, key, lexicon and connection. It leaves by *Error* with `{code, message, retryable}`.

### Types

- `speech.azure` is Azure AI Speech's REST API: settings `region`, `key` (secret) and `endpoint` (https, or http on localhost for tests). It reads the voices list (cached an hour per session) and speaks through `cognitiveservices/v1` in 24 kHz MP3, Ogg Opus or WAV. Durations come from the audio. A 401 or 403 is `auth`, 429 is `rateLimited`, 400 is `invalid`, and anything else is `unavailable`. It is priced at 15 micro-USD a character. Tests run against an `httptest` stand-in that parses the SSML, never against Azure.
- `speechtest.voice` is the Speech test server. It has the voices test-ada (en-US, with the calm and cheerful styles), test-bo (en-GB) and test-cy (sv-SE). It speaks a quiet tone as long as saying the text takes (55 ms a character plus pauses), in WAV. `speechtest.control@1` (`fail`, `clear`, `check`, `state`) scripts it and shows every call with its SSML. The live call `speechtest.call` drives it for `forge speechtest`.

Not built yet: a tenant lexicon setting (the lexicon is passed per call), voices chosen per guide, and the narration job (170k-5).
