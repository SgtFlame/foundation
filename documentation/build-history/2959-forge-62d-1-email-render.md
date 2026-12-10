## Forge 62d-1: email designs

`features/text/emailhtml` and *Render email HTML* (`email.render`): a design of blocks and a theme drawn as Outlook-safe table HTML with inline CSS, a preheader and a plain-text twin, merge fields kept, addresses checked ([BulkMail.md](../BulkMail.md) › *Built in forge 62d-1*). A campaign's email is drawn only by Render (62d-2's send job does), never by hand-joined HTML; every rendered email carries the footer with `{{postalAddress}}` and `{{preferences}}`, which the send fills.
