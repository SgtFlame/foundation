### Part 55e: invoice and quote PDFs

Built in forge 55e (`documentation/Billing.md` › *Built in forge 55e*).

- `features/text/pdfdoc` draws a simplified document layout as a PDF with go-pdf/fpdf, in a child process (`FOUNDATION_PDF_CHILD`, checked first in both `cli/main.go`s). The *Render PDF* node (`pdf.render`, `textnodes.ContributePDF`, wired in `wiring/pdf.go`) gives it as base64 for *Upload file*.
- Invoices and quotes keep `pdf`, `pdfOf` (a fingerprint of what the PDF shows) and `pdfAt`. The triggers `onInvoiceDoc` and `onQuoteDoc` enqueue `billing-renderPdf` whenever the fingerprint moves, and `billing.invoice.setPdf`/`billing.quote.setPdf` refuse a stale drawing.
- The tool `billing.documentPdf` gives the link, whether the PDF is current, and an email draft with the PDF attached (`heldBy`).

**For later parts**
- Draw any printable document with *Render PDF* from a layout built in an expression, never through a browser.
- A job that keeps something derived from a record (a file, a summary) stores a fingerprint of what it read. The trigger compares the fingerprint so that the job's own write starts nothing, and the keeping command refuses a fingerprint that moved.
- A test fixture that seeds the starter registers `textnodes.ContributePDF`, or the billing app does not publish.
