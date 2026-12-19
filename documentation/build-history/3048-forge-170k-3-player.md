### Forge 170k-3: the guide player

Built `src/guides/player/`: the pure reducer (`machine.ts`), the run store (`run.ts`: `playGuide`, `endGuide`, `useGuideRun`, the lesson workspace), `loadGuide`, removers, and `GuidePlayer` (spotlight, highlight, pointer, arrow, callout, caption, bar, ending dialog), mounted by the workbench; `src/guides/frames.ts` (`sentIn`, `madeSince`) shared with `until.ts`; the `guide` subject opener; `window.axiomGuides.play|player|control|end`.

Later parts: narration clips (170k-5) come in through `PlayOptions.clip`; the Lesson editor's preview (170k-6) and a guided lesson's *Start in Axiom* (170k-7) call `playGuide`; a new command a lesson makes gets a remover.
