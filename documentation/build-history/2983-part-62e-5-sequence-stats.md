## Forge 62e-5: sequence counts, segment enrollment and SQL storage

`GTM.md` › *Built in forge 62e-5*: the `gtm.sequenceStats` query (each sequence's enrolled, active, finished, replied, sent and held counts, live), the `gtm.enrollSegment` tool (a segment's saved view of contacts or companies, at most 500 contacts, each through `fn-gtm-enroll`), and SQL storage for `gtmEnrollment`, `gtmSequenceSend` and `gtmSequenceReply`, so counts past 10 000 records do not reach the scan limit. Later parts: count sequence records with aggregates, which run in SQL.

Also: *On record changed* gives `seq`, the change's place in the records' stream (a trigger's job keeps its event's stream and sequence beside the event, which its JSON leaves out), and the Workflows app's record triggers key their runs by it: `record._seq` is the record's latest change once the projection is settled, so two changes close together started one run. Later parts: key once-per-change work by `seq`, never by `record._seq`.
