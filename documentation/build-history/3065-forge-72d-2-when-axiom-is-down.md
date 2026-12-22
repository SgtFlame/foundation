### Forge 72d-2: the host mails when Axiom is down (2026-12-22)

`features/controlplane/watch` (checks, mail, state), the entity type `monContact` in the `infrastructure` app and in every host's desired state, `axiomd host --watch`, `cli infra contacts` ([Monitoring.md](../Monitoring.md)). `axiomd host` no longer exits while NATS is away at its start. Later parts: 72d-1 adds its fields to `monContact` rather than a second list of people.
