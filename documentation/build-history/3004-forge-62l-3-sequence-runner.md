## Forge 62l-3: the Sequence runner role

Forge's launch walk found that a sequence published by a Marketer sent nothing, since a workflow's agent holds only roles its publisher may grant. The `gtm` app now grants its own *Sequence runner* role to each sequence's workflow agent on that sequence (`onSequenceRunner`, [GTM.md](GTM.md) › *Changed in forge 62l-3*). An app whose records drive a workflow should grant that workflow's agent what its steps need, rather than rely on the publisher's grants.
