## Forge 62c-1d: link tracking and the domain check

The redirector `/t/<token>` and *Track links* (`gtm.trackLinks`) in `gtm/prefs`, `gtmSend.trackLinks`/`trackOpens`, the send job's tracked bodies ([GTM.md](../GTM.md) › *Built in forge 62c-1d*); *Check sending domain* (`mail.domainCheck`) and `dnscheck.Static` ([BulkMail.md](../BulkMail.md) › *Built in forge 62c-1d*). A bulk email's links are tracked only through signed tokens for one row and one address; every fixture that seeds the gtm app also contributes `dnscheck`.
