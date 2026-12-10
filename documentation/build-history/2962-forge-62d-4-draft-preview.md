## Forge 62d-4: draft inputs optional, preview with the postal address

`gtm.emailDraft`'s On call pins are optional (its schema required every one, so changing a draft was refused; forge's golden test `gtm-email-campaign` found it), and `gtm.emailPreview` fills the postal address from the settings (`GTM.md` › *Changed in forge 62d-4*). A function graph behind a tool marks every pin a model may leave out `optional`.
