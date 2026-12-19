### Forge 23e-3b: adopting a host made by hand (2026-12-19)

`cli infra adopt` (`infracli.Adopt`, forge's `infra-adopt`) makes the root tenant's records of a host and the instances on it that were made without an apply, under the ids an apply would use, and prints the targets to enroll their daemons as ([Infrastructure.md](../Infrastructure.md) › *Built in forge 23e-3b*). Later parts: a configuration describing such instances names them by placement and profile equal to the instance's name.
