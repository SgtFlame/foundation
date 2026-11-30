## Forge 26e, finished: notification settings, subjects and retention (2026-11-29)

`notifications` gains its section (`keepDays`, `muted`, read through `notifications.SetSettings` set in `serve.go`), skips recipients who muted a kind or may not read the notification's `Subject`, purges read notifications past `keepDays` when their recipient is notified again, and makes `Ensure` retry a racing first use. Later parts: pass a subject to *Notify* whenever a notification is about a record; mark a new notifying source's kind so people can mute it.
