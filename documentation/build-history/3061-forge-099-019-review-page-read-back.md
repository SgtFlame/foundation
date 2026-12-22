### Forge 099-019: the review page reads decisions back (2026-12-22)

The review page (`/r/<token>`) waits until the decisions a guest just sent can be read before it shows itself again, so *Approve all* no longer leaves them listed as waiting ([Approvals.md](../Approvals.md) › *Changed in forge 099-019*). Later parts: a page drawn on the server right after its own command reads that command's effect back first.
