### Forge 23e-5a: script runs as records (2026-12-20)

An `infraRun` record runs a signed script on hosts and instances: `controlplane.StartRuns` sends it once, and its CTL events fold back into the run and an `infraRunMachine` per machine from `::axiom {…}` lines; `cli infra run` starts and follows one ([ControlPlane.md](../ControlPlane.md) › *Changed in forge 23e-5a*). Later parts: show runs from these records (never from CTL directly), report per-machine facts as `controlplane.MachineEvent` lines, and never put a secret in a run's `args`.
