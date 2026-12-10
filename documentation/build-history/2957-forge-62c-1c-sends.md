## Forge 62c-1c: email sends

The gtm app's `gtmSend`/`gtmSendTo`, `gtm.send.schedule|pause|resume|cancel`, the batch job `gtm-sendBatch`, the event job `gtm-sendEvent` and its five `onBulk*` triggers ([GTM.md](../GTM.md) › *Built in forge 62c-1c*); `mailbulk/pace` and *Send allowance* ([BulkMail.md](../BulkMail.md) › *Built in forge 62c-1c*); *Preferences link* for many contacts. Send marketing email only through a `gtmSend`, whose batches check consent and suppression as they go; every fixture that seeds the gtm app contributes `mailbulk`, `bulktest` and `pace`.
