# Mail store

## Built in forge 26c-2

`features/mailstore` keeps the mailboxes Axiom holds itself, for accounts whose server keeps no folders, flags or UIDs (POP3). Forge's IMAP front (`connectors/mail/imapstore`) serves them to `mail.imap` connections with security `local`; nothing else reads them yet.

- **Where**: per tenant, a KV bucket `mailstore_<tenant>` for folders and message metadata, and an object store of the same name for the raw messages, named by their SHA-256 (a message copied to another folder shares its raw message). Get a tenant's JetStream from `Projections.JetStreamFor` (`mailstore.New(projections.JetStreamFor)`), so a tenant with its own account keeps its mail there.
- **Keys**: a folder is `a.<account>.f.<base64url name>` (`mailstore.FolderKey`), a message `a.<account>.m.<base64url folder>.<uid>`. An account id is a token (no `.`, `*`, `>`, space or `/`): the mail connection's id.
- **Folders** (`Folder{Name, Validity, UIDNext, Role, Subscribed, Created}`): `CreateFolder` (`ErrFolderExists`), `DeleteFolder` (its messages too), `RenameFolder` (a new UIDVALIDITY, the UIDs kept), `SetSubscribed`, `Folders`, `Folder` (`ErrNoFolder`). UIDVALIDITY is seconds since 2020, raised past the last one when a folder is made again.
- **Messages** (`Message{UID, Blob, Size, Date, Flags, MessageID}`, `Has` ignoring case): `Append` (the raw message stored once, a UID from the folder's `UIDNext` by an expected-revision update, so two processes appending at once get distinct, increasing UIDs), `Copy`, `Raw`, `SetFlags` (compare-and-set on the message's revision, so concurrent changes both land), `Remove`, `Messages` (UID order).
- **Watch** (`Watch(ctx, folder)`): a coalesced signal whenever the folder or one of its messages changes in any process; the IMAP front's IDLE waits on it.
- **Fenced**: only `features/mailstore` may import JetStream for it (`db/guard`'s allow list).

Not built: removing raw messages no folder uses any more (they stay in the object store), quotas, and a migration of POP3 accounts' mail into the store (forge 26c-3).

## Changed in forge 23h-1
It also keeps the mailboxes of [the mail service](MailService.md), each under the mailbox's id. `Account.Prepare` makes the usual folders once (`Defaults`), `Size` adds up what the folders hold, `Clear` removes a mailbox's mail for good, and `Store.Sweep` removes messages' text no folder holds, marking it one day and removing it the next. `mailstore/pop3store` serves one account over POP3 once somebody signed in.
