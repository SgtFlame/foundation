### Forge 170k-7: guided lessons (2026-12-19)

`nexusMessage.lessonGuide` and `nexus.lesson.add|update {guide}`; `guide.lesson {lesson}` and `guide.clip {lesson, …}` for anyone who may read a guided lesson, guests included (`guides.Deps.LessonGuide`); `GuideRef` `lesson`/`tenant`; the `guide.lesson` primitive and `playerHost`/`usePlayerHost`. See `Guides.md` › *Changed in forge 170k-7*. Tests: `TestLessons` (guide refused when missing or malformed, listed by `nexus.lessons`). Later parts: a page showing a guide to readers who hold no `guide.read` goes through a lesson.
