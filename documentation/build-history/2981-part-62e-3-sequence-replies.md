## Forge 62e-3: replies and exits

`GTM.md` › *Built in forge 62e-3*: `gtmSequenceReply`; replies read from the reps' mailbox connections (`messageArrived`), matched by In-Reply-To and References; the editable `gtm-replyClassifier`; exits on replies, bookings and a deal's stage; not-now contacts enrolled again on the date named.

Read a mailbox connection's messages only from a trigger on *On connector event* that checks a record of the app holds the connection, and fetch each in its own keyed job. Classify text with an editable agent graph and keep the action in the job, so a person can change what counts as interested without touching what happens next.
