### Part 68u-1: from a landing page into a space

Built for forge 68u-1 (`documentation/GTM.md` and `Nexus.md` › *Changed in forge 68u-1*): the landing page `join` section (`Section.Invite`, `Options.Joins`, `gtmlanding.ContributeJoins`, `Deps.Joins`), `features/gtm/join` (`Topics`, `Record`, `Links`), `nexusInvite.topics` and `nexus.invite.create {topics}`, the join page's topics, visitor, page and consents (`nexuspublic.Deps.Topics|Joined`), the gtm app's `gtmJoin`, `gtm.join.record`, `onJoin`, `gtm-joinFollow`, the `joinKeeper` role and the touch kind `join`; the snippet marks `data-axiom-join` links.

Later parts must: register `gtmlanding.ContributeJoins` with a join-link function in a fixture that publishes pages with join sections (without one every join section is a problem), and send anything a join adds to the gtm app through `gtm.join.record`'s follow-up, not the join page.
