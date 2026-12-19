### Forge 170k-5: narration clips

Built clips on guide steps (`guides.Clip`, `ClipKey`, `Current`), the `guides-narrate` job with the *Narrate segment* node, `guide.narrate`, the internal `guide.setClip`, `guide.removeClip`, the `guide.clip` and `guide.record` calls, `wiring.Env.Outbox`; in the browser `guideClips`, `recordClip`, clips played in order and cues timed by segment (`segmentStarts`, the `narrate` event).

Later parts: the Lesson editor (170k-6) shows each segment's clip state, *Regenerate* (`guide.narrate {again}`) and *Record* (`recordClip`); guided lessons (170k-7) play the published version's pinned clips (`published: true`), and guests need `guide.clip` marked for them.
