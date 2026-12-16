### Part 66g-1: client spaces shared with the client

Built for forge 66g-1 (`documentation/Clients.md` › *Changed in forge 66g-1*): the Nexus `client` space template, moderators' channels from `channel.create {moderators}` (taken by the space's owner and moderators through `onSpaceChannel`), quiet personal invites (`invite.create {quiet}`, status `ready`) and *Join link address* (`nexus.joinUrl`); in the clients app `cwClient.spaceOpen` and `reviewerContacts`, `clients.openSpace`, `clients.inviteToSpace`, `clients.removeApprover`, `clients.end` with the `client.end` command and the `clients-endGuests` job.

Later parts must: post into a client's space only when `spaceOpen` is set, in the channel `<space>-approvals` or `<space>-reports`, and find a contact's guest user through `cwClient.reviewerContacts`.
