### Forge 23e-3d: a host's inbound ports (2026-12-20)

A host pool's `inboundPorts` change existing hosts: `infra.compute@1`'s `host.setPorts`, `infra.azure`'s `SetPorts` (security group, interface link, `axiom-ports` tag) and the host kind comparing `inboundPorts`; `cli infra put` changes one item's fields and plans or applies ([Infrastructure.md](../Infrastructure.md) › *Built in forge 23e-3d*). Later parts: change a host's network only through its pool and `host.setPorts`, never in the portal, or the next plan puts it back.
