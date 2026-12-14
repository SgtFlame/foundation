## Forge 62c-1b: Amazon SES and domain checks

`mail.ses` (`features/mailbulk/ses`: SES v2 with Signature Version 4, events through SNS under the new callback scheme `sns`), its simulator `ses/sessim`, the result status `deferred`, and `mailbulk/dnscheck` ([BulkMail.md](../BulkMail.md) › *Built in forge 62c-1b*). A sender must send `deferred` recipients again under a new batch key; a callback scheme verified by a certificate the service serves (not a shared secret) is the type's own work, and `connectors/hooks`' scheme test skips it. Read DNS only through a `dnscheck.Resolver`.
