"""Makes the DOCX corpus the docx package's tests read (forge 35d-1).

The files are checked in; this script records how they were made, from
three writers: pandoc, python-docx and LibreOffice. Run it from this
folder with python3 (python-docx 1.2), pandoc and soffice on the PATH:

    python3 make.py
"""
import base64, os, re, shutil, subprocess, tempfile, zipfile

from docx import Document
from docx.enum.section import WD_ORIENT
from docx.enum.text import WD_ALIGN_PARAGRAPH, WD_COLOR_INDEX
from docx.shared import Mm, RGBColor, Inches

# a 4×3 red PNG
PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAQAAAADCAIAAAA7ljmRAAAAEklEQVR4nGP4z8CAB+GTG8HSALfKY52fTcuYAAAAAElFTkSuQmCC")
tmp = tempfile.mkdtemp()
png = os.path.join(tmp, "red.png")
open(png, "wb").write(PNG)

MD = """# Release process

How we ship **every** release, *carefully*, without ~~guessing~~.
See [the handbook](https://example.com/handbook).[^1]

## Steps

1. Freeze the branch
2. Run the checks
    - unit tests
    - the walk
3. Tag it

- [ ] Write notes
- [x] Tell support

> Ship small, ship often.

```
make release
```

| Step | Owner |
|------|-------|
| Freeze | Alice |
| Tag | Bob |

![A red square](red.png)

[^1]: The handbook is on the wiki.
"""
open(os.path.join(tmp, "in.md"), "w").write(MD)
subprocess.run(["pandoc", "in.md", "-o", os.path.abspath("pandoc.docx")], cwd=tmp, check=True)

d = Document()
d.core_properties.title = "Quarterly plan"
d.add_heading("Quarterly plan", 0)
d.add_heading("Goals", 1)
p = d.add_paragraph("Grow revenue by ")
r = p.add_run("ten percent")
r.bold = True
r.font.color.rgb = RGBColor(0xC0, 0x00, 0x00)
p.add_run(" and keep ")
r = p.add_run("churn")
r.font.highlight_color = WD_COLOR_INDEX.YELLOW
p.add_run(" low.")
c = d.add_paragraph("Centered note")
c.alignment = WD_ALIGN_PARAGRAPH.CENTER
d.add_paragraph("First bullet", style="List Bullet")
d.add_paragraph("Second bullet", style="List Bullet")
d.add_paragraph("Step one", style="List Number")
d.add_paragraph("Step two", style="List Number")
t = d.add_table(rows=3, cols=3)
t.style = "Table Grid"
for i, row in enumerate(t.rows):
    for j, cell in enumerate(row.cells):
        cell.text = f"r{i}c{j}"
t.cell(0, 0).merge(t.cell(0, 1)).text = "wide"
t.cell(1, 2).merge(t.cell(2, 2)).text = "tall"
d.add_picture(png, width=Inches(1))
d.add_paragraph("Water is H")
q = d.paragraphs[-1]
s = q.add_run("2")
s.font.subscript = True
q.add_run("O.")
cm = d.add_paragraph("Budget is tight this quarter.")
d.add_comment(cm.runs, text="Can we say how tight?", author="Carol", initials="C")
sec = d.sections[0]
sec.orientation = WD_ORIENT.LANDSCAPE
sec.page_width, sec.page_height = Mm(297), Mm(210)
sec.header.paragraphs[0].text = "Acme confidential"
sec.footer.paragraphs[0].text = "Plan 2026"
d.save("pythondocx.docx")

# tracked changes: one insertion and one deletion by Dana, written into
# a copy of the python-docx file's document part
src = zipfile.ZipFile("pythondocx.docx")
out = zipfile.ZipFile("tracked.docx", "w", zipfile.ZIP_DEFLATED)
for item in src.infolist():
    data = src.read(item.filename)
    if item.filename == "word/document.xml":
        xml = data.decode()
        xml = xml.replace("<w:t>Centered note</w:t></w:r>",
            '<w:t>Centered note</w:t></w:r><w:ins w:id="901" w:author="Dana" w:date="2026-11-01T10:00:00Z"><w:r><w:t xml:space="preserve"> added</w:t></w:r></w:ins>'
            '<w:del w:id="902" w:author="Dana" w:date="2026-11-01T10:01:00Z"><w:r><w:delText xml:space="preserve"> removed</w:delText></w:r></w:del>', 1)
        data = xml.encode()
    out.writestr(item, data)
out.close()

# LibreOffice's own writing of the pandoc file
subprocess.run(["soffice", "--headless", "--convert-to", "docx:MS Word 2007 XML", "--outdir", tmp, os.path.abspath("pandoc.docx")], check=True, capture_output=True)
shutil.copy(os.path.join(tmp, "pandoc.docx"), "libreoffice.docx")
