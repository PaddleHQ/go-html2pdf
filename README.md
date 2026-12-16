# go-html2pdf

A pure Go library that renders HTML to PDF, modeled on
[wkhtmltopdf](https://wkhtmltopdf.org/).

It keeps wkhtmltopdf's document model (page, cover and table-of-contents
objects) and its full option vocabulary, but needs no external programs: no
wkhtmltopdf binary, no browser, no cgo. HTML parsing, CSS, layout, font
subsetting and PDF writing are all implemented in this module. Its
dependencies are Google's Brotli decoder (for WOFF2 fonts) and
`golang.org/x/text` (legacy character encodings and Unicode normalization).

**Requirements:** Go 1.26 or later.

```go
import html2pdf "github.com/PaddleHQ/go-html2pdf"

doc := html2pdf.New(
	html2pdf.PageSize("Letter"),
	html2pdf.MarginTop("20mm"),
)

doc.AddCover("cover.html")
doc.AddTOC()

doc.AddPage("https://example.com/report.html",
	html2pdf.PrintMediaType(true),
	html2pdf.HeaderLeft("[title]"),
	html2pdf.FooterCenter("Page [page] of [topage]"),
)

if err := doc.WriteFile("report.pdf"); err != nil {
	log.Fatal(err)
}
```

One-liners for the simple cases:

```go
pdf, err := html2pdf.FromHTML(ctx, "<h1>Hello</h1>")
pdf, err := html2pdf.FromURL(ctx, "invoice.html", html2pdf.PageSize("Letter"))
```

They take the options of `New`: global options, and page options for the
one page.

## Options

Configuration uses functional options, each named after the wkhtmltopdf flag
it mirrors (`--page-size` → `PageSize`, `--footer-center` → `FooterCenter`,
`--toc-header-text` → `TOCHeaderText`). They are documented in
[options.go](options.go). There are three kinds:

- `GlobalOption` — document-wide settings (page size, margins, outline, …),
  passed to `New`.
- `PageOption` — per-object settings (loading, links, headers and footers,
  …), passed to `AddPage`, `AddHTML`, `AddCover`, `AddCoverHTML` or
  `AddTOC`. Passed to `New` instead, they become the defaults of every object,
  and options given to an `Add` method override them.
- `TOCOption` — table-of-contents settings, passed to `AddTOC`.

Leaving an option out gives wkhtmltopdf's default, so switches that are on by
default are spelled as their negative flag (`NoBackground` for
`--no-background`, `DisableExternalLinks`, `NoOutline`, …). Switches take a
`bool`, so a default set on `New` can be turned off for one object.
Repeatable flags (`CustomHeader`, `Post`, `Replace`, `Allow`, …)
add to the list each time they are given. Lengths are strings in
wkhtmltopdf's `unitreal` syntax (`"10mm"`, `"1in"`, bare numbers are
millimeters).

Options are checked when they are given. An invalid value (an unknown page
size, a negative limit or margin, a header with a line break, …) is recorded
with an error wrapping `ErrInvalidOption` that names the option;
`Document.Err` reports these errors, along with font files `AddFont` could
not load and option combinations that cannot work together (PDF/A with
encryption or `EnableForms`, an invalid PDF password), and converting the
document fails with them before doing any work.

`Logger(l)` sends the conversion's messages to a `*slog.Logger`; without it
they are discarded. Progress is logged at `slog.LevelInfo` in three steps
named like wkhtmltopdf's ("Loading pages (1/3)"; wkhtmltopdf counts six), and documents, resources and fonts that fail
to load while the conversion carries on at `slog.LevelWarn`. Messages are
constant: the URL concerned is in the `url.full` attribute, without any
user name or password it carries, and the error in `exception.message`. Errors that stop the conversion are returned, not
logged.

## How it maps to wkhtmltopdf

| wkhtmltopdf | go-html2pdf |
|---|---|
| Global and outline options | `GlobalOption`s passed to `New` |
| Page options before the first object | `PageOption`s passed to `New` |
| `<input>` / `page <input>` | `AddPage(input, …)`, or `AddHTML(html, …)` for an in-memory string |
| `cover <input>` | `AddCover(input, …)` / `AddCoverHTML(html, …)` |
| `toc` | `AddTOC(…)` with `TOCOption`s and `PageOption`s |
| `--header-*`, `--footer-*` | `HeaderLeft`, `FooterCenter`, `HeaderLine`, … |
| `<output file>` | `Write`, `WriteContext`, `WriteFile`, `WriteFileContext`, `Bytes`, `BytesContext` |

Behavior carried over from wkhtmltopdf:

- Headers and footers: left/center/right text with `[page]`, `[frompage]`,
  `[topage]`, `[webpage]`, `[section]`, `[subsection]`, `[date]`, `[isodate]`,
  `[time]`, `[title]`, `[doctitle]`, `[sitepage]`, `[sitepages]` and `--replace`
  variables (case-insensitive), font, line and spacing; or an HTML document.
  The top and bottom margins grow to fit them unless set explicitly; if
  they grow until no room is left for content, the conversion fails.
- Table of contents and PDF outline built from `h1`–`h6`, with links, back
  links, `--outline-depth`, `--dump-outline`, and the structure and styling of
  the default TOC style sheet.
- Internal (`#anchor`) and external links, `--page-offset`, covers without
  header/footer, `--exclude-from-outline`.
- Loading over HTTP(S) with custom headers, basic auth (`HTTPUsername`,
  `HTTPPassword`: sent only to answer a `401` Basic challenge from the host
  of the object's own page, then with that host's later requests, never to
  other hosts), POST fields and files, proxy, client certificates, and
  `--load-error-handling` / `--load-media-error-handling`
  (`LoadErrorHandling(html2pdf.LoadIgnore)`, with `LoadAbort`, `LoadIgnore`
  or `LoadSkip`). A document that fails to load reports an `*HTTPError`
  (with its status code), `ErrLocalFileBlocked`, `ErrBlockedAddress` or
  `ErrResourceTooLarge` through `errors.As` and `errors.Is`.
- Local file access is blocked by default exactly as in 0.12.6: a local
  document cannot read other local files (images, style sheets) unless
  `EnableLocalFileAccess` or `Allow` says so, and even then only regular
  files: a named pipe or a device is refused.
- Page scale and smart shrinking, as measured from wkhtmltopdf 0.12.6: a page
  is laid out at a viewport 1.25 times the width of the content area (at 96
  CSS px per inch) and scaled down to fit, so 1 CSS px is 0.6pt and a 630px
  email layout takes 378pt of the page. Content wider than that widens the
  viewport, up to 2 times, and is scaled further. `DisableSmartShrinking`
  gives 0.75pt per px and clips wide content; `Zoom` scales every CSS length;
  `DPI` and `ViewportSize` do not change the size, as in wkhtmltopdf. HTML
  headers and footers and the table of contents use the same scale; text
  header and footer font sizes are in points.
- The page background (from `html` or `body`) fills the content area, not
  the page margins, down to the end of the document: the last page is filled
  only as far as the content reaches, unless the document is in quirks mode
  (no or a legacy doctype) and shorter than a page.
- `--zoom`, `--grayscale`,
  `--image-dpi`, `--image-quality`, `--lowquality`, `--copies`, `--collate`,
  `--print-media-type`, `--user-style-sheet`, `--minimum-font-size`,
  `--enable-forms` (text fields and checkboxes become PDF form fields).
- Table header rows (`<thead>`) repeat on every page a table spans.
- Media queries, as measured from wkhtmltopdf 0.12.6 (see below).
- Pagination as in wkhtmltopdf's WebKit: a top margin that adjoins the top of
  a page is dropped (the body's margin, and any collapsing through it, on the
  first page; a block's after a forced page break; a margin that would cross
  into the next page). `orphans` and `widows` are enforced only when set
  (their initial value behaves as `auto`): with fewer than `orphans` lines
  before a break the paragraph moves to the next page, and with fewer than
  `widows` after the last break lines move over, leaving at least `orphans`
  (2 if unset) behind.
- `@page` rules are ignored by default, as in wkhtmltopdf: page size and
  margins come from the options. `CSSPageRules(true)` opts in to taking
  `size` (A3, A4, A5, B4, B5, JIS-B4, JIS-B5, Letter, Legal, Ledger, with
  `portrait`/`landscape`, or one or two lengths) and `margin` from the
  `@page` rules of the first page or cover object that declares them, for whatever
  the options leave unset. A size and margins that would leave no room for
  content are ignored. The document keeps one page size, and
  `@page :first/:left/:right` are parsed but not applied.

Beyond what wkhtmltopdf's old WebKit offers:

- **Flexbox**, in all three syntaxes: `display: flex`, `-webkit-box` and
  `-ms-flexbox` with their property spellings (`flex`, `-webkit-box-flex`,
  `-ms-flex`, `justify-content` / `-webkit-box-pack` / `-ms-flex-pack`, …).
  Row and column directions, wrapping, grow/shrink/basis, `gap`, `order`,
  `justify-content`, `align-items`/`align-self` and auto margins. A box
  declared `display: -webkit-box` (including the common
  `display: -webkit-box; display: flex` pair, since wkhtmltopdf ignores
  `display: flex`) is laid out like wkhtmltopdf's 2009 box model, reading only
  the `-webkit-box-*` properties: children are sized to their content and do
  not shrink unless they have `-webkit-box-flex`. With `display: flex` alone
  the current specification applies, where items shrink but not below their
  min-content width (wkhtmltopdf would render such a box as a block).
- **Right-to-left and mixed-direction text**: the full Unicode Bidirectional
  Algorithm (UAX #9), Arabic contextual shaping with lam-alef ligatures,
  bracket mirroring, the `dir` attribute and CSS `direction`. In right-to-left
  blocks text aligns right and list markers, table columns and flex rows are
  mirrored.
- **SVG as vector graphics**: inline `<svg>`, `<img src="x.svg">` and SVG
  background images, including paths, shapes, transforms, gradients, clip
  paths, text, `<use>`/`<symbol>` and `currentColor`.

## Differences from wkhtmltopdf

wkhtmltopdf embeds a full browser engine (Qt WebKit). This library has its own
layout engine instead, so output is close in structure but not pixel-identical,
and these limits apply:

- **Media queries see wkhtmltopdf's 0x0 viewport, not the page.** Like
  wkhtmltopdf 0.12.6, `@media` rules, `@import` media and the `media`
  attribute of `<style>` and `<link>` are evaluated once, before printing,
  against the on-screen viewport, which is 0px wide and 0px high unless
  `ViewportSize` sets it. So responsive email templates get their
  `@media (max-width: 600px)` mobile rules and `(min-width: …)` rules never
  apply, whatever the page size, orientation, `Zoom`, `DPI` or smart
  shrinking. `device-width`/`device-height` are a fixed 1366x768 (as
  measured on macOS; wkhtmltopdf may take them from the host's screen),
  `-webkit-device-pixel-ratio` is `DPI`/96, orientation is portrait when
  the height is at least the width, and the evaluator copies the old WebKit
  parser: an invalid entry voids the whole list, an invalid `media`
  attribute falls back to HTML 4 descriptors (`"screen print"` applies to
  screen), and newer features such as `resolution`, `hover` and
  `prefers-color-scheme` never match. Earlier versions of this library used
  the layout width instead; `LayoutMediaQueries(true)` restores that
  behavior (the page's content box in CSS px), for documents written for
  browsers. `vw` and `vh` units, which wkhtmltopdf does not support, still
  use the layout width and page height.
- **No JavaScript.** There are no options for `--run-script`,
  `--javascript-delay`, `--window-status`, `--debug-javascript` or
  `--no-stop-slow-scripts`. `<noscript>` content is rendered. For HTML headers and footers, the
  convention from wkhtmltopdf's documentation is applied natively: elements
  whose class is a variable name (`<span class="page">`) receive its value.
- **No cookies.** `--cookie` and `--cookie-jar` are accepted and ignored:
  requests carry no cookies, and cookies that responses set are not kept.
- **CSS coverage is roughly CSS 2.1.** Supported: the cascade with the usual
  selectors and `@media`/`@import`/`@font-face`, block and inline layout,
  margin collapsing, floats and clear, inline-block, tables (auto layout,
  colspan/rowspan, collapsed borders approximated), lists, relative,
  absolute and fixed positioning, `z-index`, `overflow` clipping (rounded by
  `border-radius`, across page breaks) with `text-overflow: ellipsis`,
  backgrounds (color and image), borders with radius,
  opacity, text alignment/decoration/transform, `white-space`,
  `page-break-before/after/inside` (and `break-before/after: page`,
  `break-inside: avoid-page`, which wkhtmltopdf ignores), `orphans`,
  `widows`, `@media` (see above),
  `rgba()`/`hsla()` colors, flexbox, CSS custom properties (`--name: value`,
  inherited, with `var(--name, fallback)` in any property including
  shorthands, cycle detection and invalid-at-computed-value-time fallback to
  the inherited or initial value) and the math functions `calc()`, `min()`,
  `max()` and `clamp()` wherever a length, percentage or number is accepted
  (percentages resolve against the same base as a plain percentage, at layout
  time). Not supported: grid (falls back to block layout), transforms, CSS
  gradients, shadows, multi-column. Variable and math limits: no `@property`
  (custom properties are never typed or animated), `env()`, `attr()` outside
  `content`, or the CSS Values 4 math functions beyond those four
  (trigonometric, `round()`, `mod()`, `abs()` and so on); math functions do
  not apply to angles, times or color components; and in
  table column sizing a mixed `calc(% + px)` cell width counts as `auto`.
  Flexbox omissions: `align-content`, `wrap-reverse` ordering, baseline
  alignment (treated as start) and wrapping in column direction.
- **`position: fixed` is not repeated on every page.** As in wkhtmltopdf
  0.12.6, a fixed box is placed once, against the initial containing block:
  `top: 0` is the top of the first page and `bottom: 0` the end of the
  document. Use `HeaderHTML`/`FooterHTML` for content on every page.
- **Stacking is simplified.** Positioned boxes paint in CSS painting order
  (negative `z-index`, in-flow content, `z-index: auto`/0 in tree order,
  positive `z-index`), and a positioned box with an integer `z-index` keeps
  its descendants together. Opacity, transforms and flex items with a
  `z-index` do not create stacking contexts, and positioned inline boxes paint
  with the flow. `overflow: scroll` and `auto` clip like `hidden`.
- **Custom TOC XSL is not supported.** The table of contents is generated
  natively, without an XSL style sheet: passing `XSLStyleSheet` fails with
  `ErrXSLNotSupported`, and there is no equivalent of
  `--dump-default-toc-xsl`. All other TOC options are honored.
- **Fonts.** TrueType and OpenType fonts, with TrueType (`glyf`) or
  PostScript (CFF) outlines, including .ttc/.otc collections (system fonts,
  `@font-face` with `format("truetype")`/`format("opentype")`, `AddFont`),
  are subset and embedded with full Unicode support. WOFF and WOFF2 web fonts
  (`format("woff")`/`format("woff2")`) are decoded first; WOFF2 font
  collections are not supported. Variable CFF2 fonts and bitmap color fonts
  (`sbix`, `CBDT`) are not usable; `COLR` color fonts, version 0 or 1, are
  drawn as vector graphics. A family may be declared by several `@font-face` rules,
  as Google Fonts does (one rule per weight, style and Unicode subset):
  `font-weight` (a number, `normal`/`bold`, or a range such as `100 900`),
  `font-style` and `unicode-range` (`U+0041`, `U+0100-024F`, `U+4??`,
  comma-separated) are honored, faces are matched to the requested weight
  with the CSS rules (so 300, 400 and 700 faces are kept apart, and 500
  falls back to 400), and among rules with the same descriptors the one
  declared last wins where their ranges overlap. A document's `@font-face`
  rules apply to that document only, not to the other pages, covers,
  headers or footers of the same conversion. A face is downloaded only
  when the document uses a character in its range (or, for the line
  metrics, when its range includes the space), as browsers do. Each
  character is drawn with the first face, through the `font-family` list,
  whose range includes it and that has a glyph for it: the requested
  family's best-matching face first, then its other faces, then the next
  family in the list (installed families included), and only then an
  installed font that has it, chosen in a fixed order, in the requested
  weight where the family has it: for Han, Noto Sans CJK JP or Source Han
  Sans first, then the other well-known CJK families; for kana and Hangul,
  the Japanese and Korean families first; for Thai, Lao, the Indic scripts,
  Sinhala, Myanmar, Khmer and Ethiopic, the script's Noto Sans font, then
  its Noto Serif font (Thai and Lao also try their common system fonts).
  A character drawn as an emoji (one whose default presentation is emoji,
  or any emoji followed by U+FE0F or a keycap) skips generic families such
  as `sans-serif`, whose fonts draw emoji as text, and falls back to a
  `COLR` color font first, then to a monochrome emoji font such as Noto
  Emoji; a family the list names still draws it if it covers the whole
  sequence. Flags, skin tones, keycaps and sequences joined by U+200D stay
  in one font and are shaped, so the font draws each as one glyph. For
  color emoji install `Noto-COLRv1.ttf` from
  [googlefonts/noto-emoji](https://github.com/googlefonts/noto-emoji);
  Alpine's `font-noto-emoji` is the `CBDT` bitmap build, which is not used.
  If no installed font has the character, a warning naming the script is
  logged once. The line height comes from the first face whose range
  includes the space. wkhtmltopdf 0.12.6 ignores `unicode-range` (the last
  rule declared for a family draws every character); this follows the CSS
  specification and browsers instead. `font-stretch` and synthetic bold or
  italic are not supported, and a font that is the only face of the only
  family in its `font-family` list, with no `unicode-range`, is trusted for
  ASCII: ASCII characters it lacks are drawn as missing glyphs rather than
  taken from a fallback font. On Linux, fonts are found under `/usr/share/fonts`,
  `/usr/local/share/fonts`, `~/.fonts`, `~/.local/share/fonts` and the XDG
  data directories. fontconfig is not used, so its configuration (aliases,
  `rejectfont`, `selectfont`) has no effect: every font in those directories
  can be chosen. For CJK text install e.g. `fonts-noto-cjk` (Debian/Ubuntu;
  `google-noto-sans-cjk-fonts` on Fedora, `font-noto-cjk` on Alpine) or
  `fonts-wqy-zenhei`; for the other scripts above, their Noto fonts
  (`fonts-noto-core` on Debian/Ubuntu; `font-noto-thai`, `font-noto-tamil` and
  so on on Alpine). Without any TrueType or OpenType font the PDF base-14
  fonts are used (Latin-1 only). Pair kerning is applied like wkhtmltopdf
  applies it: not by default, but under `text-rendering: optimizeLegibility`
  or `geometricPrecision` (inherited, at any font size, letter-spacing or
  not); `font-kerning: normal` (or `-webkit-font-kerning`) also turns it on
  and `font-kerning: none` off, which wkhtmltopdf ignores. Kerning comes from
  the GPOS `kern` feature (pair adjustments for the Latin or default
  script) or else the legacy `kern` table, applies between characters of
  one element drawn in the same font, and is not applied to right-to-left
  text or the base-14 fonts. Words in the Indic scripts, Sinhala, Thai, Lao,
  Tibetan, Myanmar and Khmer, and words with combining marks, are shaped
  with go-text (a Go port of HarfBuzz): ligatures, reordering and mark
  positioning, as the font defines them. Arabic is shaped through Unicode
  presentation forms (needs a font that has them, such as Arial); Syriac,
  Thaana and N'Ko are not shaped. Text is stored in visual order, so copying
  right-to-left text out of the PDF depends on the viewer.
- **Images.** PNG, JPEG, GIF and SVG. SVG limits: no markers, masks, filters,
  patterns or `textPath`; an inline `<svg>` is styled by the page's style
  sheets as well as its own `<style>` and attributes, and inherits `color`,
  font properties and custom properties from its parent.
  There are no options for `--checkbox-svg` and friends; form controls are
  drawn natively.
- `[date]` and `[time]` default to the fixed `1/2/06` and `3:04 PM` formats
  rather than the system locale. `DateFormat` and `TimeFormat` take Go time
  layouts (for example `"02/01/2006"`, `"15:04"`), `Location` chooses the time
  zone (also used for the PDF creation date) and `Now` fixes the clock so that
  output is reproducible.
- Flags that would have no effect (`--cache-dir`, `--enable-plugins`,
  `--proxy-hostname-lookup`, `--use-xserver`) and command-line actions
  (`--help`, `--version`, …) have no equivalent option.
- Each HTTP request times out after 30 seconds by default (see `Timeout`).

## Document metadata and PDF/A

`Title`, `Author`, `Subject`, `Keywords`, `Creator` and `Lang` set the
document metadata. Left out, the title comes from the first document's
`<title>` (as in wkhtmltopdf), and, unlike wkhtmltopdf 0.12.6, which leaves
them empty, the author, subject and keywords come from the first document's
`<meta name="author">`, `<meta name="description">` and
`<meta name="keywords">`, and the language from its `<html lang>`. The
values go into the PDF Info dictionary (with the creation and modification
dates, both from the conversion clock that `Now` and `Location` control) and
the language into the catalog's `/Lang`; viewers are asked to show the title
instead of the file name. `XMPMetadata(true)` also writes them as an XMP
metadata stream. It is off by default to keep small documents small (it adds
about 1 KB) and is always on for PDF/A.

`PDFA(html2pdf.PDFA2b)` (or `PDFA3b`) produces a document that claims
PDF/A-2b (or PDF/A-3b) conformance, for archiving: PDF 1.7 with XMP metadata including the
PDF/A identification, an embedded sRGB ICC output intent (a profile generated
by the library), only embedded fonts and the Print flag on every link.
PDF/A-1 is not offered because it forbids the transparency that opacity,
`rgba()` colors, gradients and PNG transparency are drawn with. Content that
cannot be written as PDF/A makes the conversion fail with an error wrapping
`ErrPDFA` rather than produce a non-conforming file:

- text (including headers, footers, the table of contents and SVG text) that
  would use a standard PDF font because no installed or added TrueType or
  OpenType font matches it; add one with `AddFont` or `@font-face`;
- a character that no available font has a glyph for;
- `EnableForms`, since form fields depend on an unembedded font and on the
  viewer generating their appearance.

Conformance has been checked with veraPDF 1.30.4 (PDF/A-2B and PDF/A-3B
profiles) on the layout test fixtures and a set of documents using images
with alpha, opacity, gradients, SVG, links, outlines, a table of contents,
HTML headers, grayscale output and CFF-based CJK fonts, on macOS, all of
which passed. That is not a guarantee for every input,
and the test suite itself does not run veraPDF: it checks the structural
requirements (XMP well-formed and consistent with the Info dictionary, output
intent and ICC profile, embedded fonts, annotation flags) and, on macOS, that
PDFKit reads the metadata.

## Password protection

`UserPassword`, `OwnerPassword` and `Permissions` encrypt the PDF with the
standard security handler (none of them exists in wkhtmltopdf):

```go
pdf, err := html2pdf.FromHTML(ctx, html,
    html2pdf.UserPassword("open sesame"),        // needed to open the file
    html2pdf.OwnerPassword("admin secret"),      // opens it without restrictions
    html2pdf.Permissions(html2pdf.PermitPrint|html2pdf.PermitAccessibility))
```

- **Cipher.** AES-256 (security handler revision 6 of ISO 32000-2, with the
  SHA-256/384/512 password hash, a random file key and a random IV for every
  string and stream) is the default; the file is written as PDF 1.7 with
  Adobe extension level 8. `EncryptionCipher(html2pdf.CipherAES128)` selects
  AES-128 (revision 4, PDF 1.6) for older viewers. RC4 is not offered. Every
  string and stream is encrypted, including the XMP metadata
  (`/EncryptMetadata true`), the outline, link URIs and form field values;
  only what the standard exempts (the encryption dictionary, the trailer
  `/ID` and the cross-reference stream) stays in clear.
- **Passwords.** Any of the three options turns encryption on. With an empty
  user password (or only `OwnerPassword` or `Permissions`) anyone can open
  the document, with the permissions applied. Without `OwnerPassword` the
  owner password is random, so no password lifts the restrictions. AES-256
  passwords are UTF-8 truncated to 127 bytes; SASLprep (RFC 4013), which the
  standard asks readers and writers to apply, is not, so use passwords in
  normalized (NFC) form. **Use ASCII passwords** where Apple's Preview and
  PDFKit will open the file: they reject non-ASCII AES-256 passwords that
  Apache PDFBox accepts. AES-128 passwords are limited to 32 characters of
  PDFDocEncoding (roughly Latin-1); others are an invalid option.
- **Permissions are advisory.** `PermitPrint`, `PermitPrintHighQuality`,
  `PermitModify`, `PermitCopy`, `PermitAnnotate`, `PermitFillForms`,
  `PermitAccessibility` and `PermitAssemble` (default `PermitAll`) are flags
  a viewer is asked to honor; the user password decrypts the whole file, so
  anyone who has it can remove the restrictions with other tools, and the
  owner password does not prevent that. Only the user password protects the
  content.
- **Not reproducible.** Encrypted output uses fresh random keys and IVs from
  `crypto/rand` every time, so two conversions differ even with `Now`; this is
  the one exception to reproducible output.
- **PDF/A** forbids encryption: combining these options with `PDFA` fails
  with an error wrapping `ErrPDFA`.
- **Cost.** AES-256 key derivation takes about 5 ms per document; encrypting
  strings and streams adds a few percent to the conversion time. Encrypted
  strings are stored in hex with an IV and padding, so a document with many
  links and outline entries grows (about 18% for 7,200 links) unless
  `CompactPDF` is also used, which removes the growth.

Encryption is checked by the test suite with its own reader (both ciphers,
user and owner passwords, permission bits, every string and stream) and, on
macOS, with PDFKit (locking, unlocking with each password, permission flags
and text); it was also checked by hand with Apache PDFBox 3.0.3.

## Compact output

`CompactPDF(true)` writes PDF 1.5 with object streams: objects other than
streams (pages, annotations, outline entries, fonts' dictionaries…) are
packed, 100 at a time, into compressed object streams, and the
cross-reference table becomes a compressed cross-reference stream. A 67-page
document with 7,200 links and 800 outline entries shrinks from 1.61 MB to
324 KB, and a 100-page table report from 739 KB to 349 KB; page content,
fonts and images are unchanged, so image-heavy documents gain little. It
costs a few percent of conversion time.

It is off by default for fidelity with wkhtmltopdf, which writes PDF 1.4
with a classic cross-reference table, and because some old PDF consumers
(pre-PDF 1.5 readers and simple parsing tools) cannot read cross-reference
streams. It has no effect with `NoPDFCompression`, combines with encryption
(the object streams are encrypted, the strings inside them are not
separately) and with `PDFA` (PDF/A-2b files with object streams pass
veraPDF 1.30.4). Unencrypted compact output is reproducible with `Now`.

## Tagged PDF (accessibility)

`TaggedPDF(true)` (`--tagged-pdf`) writes the document's logical structure,
which screen readers, reflow and text extraction use, as a PDF structure tree
(PDF 1.7, `/MarkInfo << /Marked true >>`, a `/Document` root, a ParentTree,
`/StructParents` and `/Tabs /S` on every page). It is off by default, and with
it off the output is byte for byte what it was without the option. The
structure follows document order, whatever the painting order (z-index,
positioned and floated boxes) and pagination:

| HTML | Structure |
|---|---|
| `h1`–`h6`, `role="heading"` with `aria-level` | `H1`–`H6` |
| `p` | `P` |
| `ul`, `ol` / `li` | `L` / `LI` with `Lbl` (a numbered marker) and `LBody` |
| `table`, `caption`, `thead`, `tbody`, `tfoot`, `tr` | `Table`, `Caption`, `THead`, `TBody`, `TFoot`, `TR` |
| `th`, `td` | `TH` with `/Scope` (from `scope`, or Column in a `thead` or a first row of headers, Row for a header starting a row), `TD`; `/RowSpan` and `/ColSpan` |
| `a href` | `Link`, with an object reference to each of its link annotations, which get `/StructParent` and `/Contents` (`aria-label`, `title`, the link text, an image's alt or the URL) |
| `img`, inline `svg`, `role="img"` | `Figure` with `/Alt` (`alt`, `aria-label`, `title`, an SVG's `<title>`) and `/BBox` |
| `figure`, `figcaption` | `Figure`, `Caption` |
| `blockquote`, `q`, `pre`/`code`/`kbd`/`samp` | `BlockQuote`, `Quote`, `Code` |
| `section`, `article` | `Sect`, `Art` |
| form fields, with `EnableForms` | `Form`, with an object reference to the widget, which gets `/StructParent` and `/TU` |
| other block elements (`div`, `nav`, `header`, `main`, …) | `Div` |
| an element whose `lang` differs from its parent's | `/Lang` on its element (a `Span` or `Div` if it has none) |

Inline elements otherwise add no element of their own. Everything drawn is
either tagged content (a marked-content sequence with an MCID tied to its
element; an element may own several, on several pages) or an artifact:
backgrounds, borders, rules and underlines, list bullets drawn as shapes,
checkboxes and radio buttons drawn without `EnableForms`, images with
`alt=""` or `role="presentation"`, anything inside `aria-hidden="true"`,
table header rows repeated on continuation pages, and page headers and
footers (`/Pagination` artifacts with subtype Header or Footer). A table with
`role="presentation"` loses its table structure. With `Copies`, each copy
gets its own elements, in page order. Right-to-left text, which is drawn in
visual order, carries its logical order as `/ActualText`; Arabic text keeps
its presentation forms there. A warning is logged when the document has no
title or no language.

Not covered: links in HTML page headers and footers and the back links of
`EnableTOCBackLinks` are not in the structure tree; there is no `RoleMap` and
no custom structure types; `display` does not change an element's structure
type (a `div` with `display: table` is a `Div`); CSS generated content is
tagged with its element; and form fields are only tagged on the first copy,
the only one that has them.

PDF/UA conformance has **not** been checked with a validator such as veraPDF
or PAC. The tests parse the output and check the invariants (every MCID on
every page in the ParentTree and in exactly one element, balanced and legally
nested marked content that never straddles `q`/`Q` or `BT`/`ET`, element
types in document order, alt text, tagged annotations with object references,
artifacts), check that macOS PDFKit extracts the same text from tagged and
untagged output, and the drawing was compared, page by page, with PDFKit and
Quick Look renders of tagged and untagged files. No machine check can judge
whether alt text is meaningful: that is up to the HTML.

Tagging costs size and time, mostly for the structure elements, one object
each, and the ParentTree. In `BenchmarkConvertTagged` (on a 2.8 GHz Intel Core i7), a
3,000-paragraph text document with links and inline code grows from 686 KiB to
2,013 KiB and takes about 28% longer to convert (148 → 189 ms), and 5,000
table rows grow from 1,042 KiB to 3,494 KiB (about 24% longer). `CompactPDF`
packs the structure elements into compressed object streams: tagged and
compact, the same documents are 456 KiB (181 KiB compact untagged) and
1,401 KiB (1,028 KiB).

## Converting untrusted HTML

The defaults suit converting your own documents. A service that converts HTML
or URLs supplied by others should also restrict what a document can make the
converter fetch. These options have no wkhtmltopdf equivalent.
`BlockPrivateNetworks`, `MaxResourceSize` and `HTTPTransport` are global
options. `Proxy`, `Timeout` and `FileSystem` are page options, set per
object, and a page's `Proxy` narrows `BlockPrivateNetworks` for that object
to the checks described below, so do not let users choose it:

- `BlockPrivateNetworks(true)` refuses connections to loopback, private
  (RFC 1918, RFC 6598, IPv6 ULA), link-local (including the cloud metadata
  address 169.254.169.254), unspecified, multicast and other special-purpose
  addresses, judging NAT64, 6to4 and IPv4-mapped addresses by the IPv4
  address they embed; a refused connection fails with `ErrBlockedAddress`. It checks the resolved
  address of every connection, redirects included, so DNS rebinding cannot get
  past it. Through a proxy, the proxy resolves host names, so only `localhost`
  and private IP literals are refused; enforce the policy in the proxy too.
- `Timeout(d)` limits each HTTP request (default 30s; `0` restores the
  default and a negative duration disables the limit). Use
  `WriteContext` with a deadline to bound the whole conversion.
- `MaxResourceSize(n)` caps the size of each document, image or style sheet
  (default 256 MiB); larger ones fail with `ErrResourceTooLarge` instead of
  being truncated.
- `FileSystem(fsys)` reads local files from an `fs.FS` instead of the disk.
  Use the FS of an `os.Root` (`root.FS()`) to confine documents to a
  directory: an `os.DirFS` follows symbolic links out of its directory, so
  it does not. The usual rules still apply on top: local documents read
  other files only with `EnableLocalFileAccess` or `Allow` (folders of
  `fsys`), and remote documents never read local files.
- `HTTPTransport(rt)` sends requests through your own `http.RoundTripper`.
  An `*http.Transport` is cloned and `Proxy`, client certificates and
  `BlockPrivateNetworks` are applied to the clone; other round trippers cannot
  be combined with those options.

Redirects are followed at most 10 times. Do not let users choose the paths
given to `Allow`, `PostFile`, `UserStyleSheet`, `HeaderHTML` or `FooterHTML`.

```go
root, err := os.OpenRoot("/srv/templates")
if err != nil {
	return err
}
defer root.Close()
d := html2pdf.New(
	html2pdf.BlockPrivateNetworks(true),
	html2pdf.Timeout(10*time.Second),
	html2pdf.MaxResourceSize(20<<20),
	html2pdf.FileSystem(root.FS()),
)
d.AddHTML(untrusted)
ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
defer cancel()
err = d.WriteContext(ctx, w)
```

### Panics, deadlines and resource limits

The HTML, CSS, SVG, images and fonts of an untrusted document go straight
into the package's parsers and layout engine, which are hardened against
hostile input as follows.

**Panics are contained.** Every conversion entry point (`Write`,
`WriteContext`, `Bytes`, `WriteFile`, `WriteFileContext`, `FromHTML`,
`FromURL`) returns a panic inside the conversion as a `*PanicError` carrying
the panic value and stack, instead of crashing the calling goroutine. A
panic is a bug: please report it.

**A failed conversion leaves the output file as it was.** `WriteFile` and
`WriteFileContext` write to a temporary file in the same directory and rename
it over the target once the PDF is complete; a symbolic link, even a dangling
one, is written through, not replaced. A device, a named pipe or a file
in a directory where no file can be created is written in place instead,
from a copy of the PDF in memory, once the conversion has succeeded; only an
error during that final write can leave such a target partly written.

```go
var pe *html2pdf.PanicError
if errors.As(err, &pe) {
	log.Printf("html2pdf bug: %v\n%s", pe.Value, pe.Stack)
}
```

**Set a deadline.** `WriteContext` checks its context throughout loading,
layout, painting and writing, so a deadline bounds the total time of a
conversion whatever the input. This is the main defense against documents
that are merely large or slow; the error wraps `context.DeadlineExceeded` or
`context.Canceled`.

```go
ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
defer cancel()
err := doc.WriteContext(ctx, w)
```

**Hard limits** stop a conversion with an error wrapping `ErrLimitExceeded`
(test with `errors.Is`) that names the limit. The defaults are far above what
real documents need; lower them to bound memory more tightly.

| Option | Default | Bounds |
|---|---|---|
| `MaxPages` | 10,000 | pages in the PDF, counting copies |
| `MaxBoxes` | 2,000,000 | layout boxes (about one per element and run of text) per document; memory grows by roughly 1–4 KB per box |
| `MaxImagePixels` | 50 million | pixels of one raster image; larger images are left out like broken images |
| `MaxTotalImagePixels` | 1 billion | pixels of all raster images decoded for the PDF |
| `MaxTotalResourceSize` | 1 GiB | bytes read for all documents and resources, from the network and files; responses served from a `ResourceCache` read nothing and do not count |

Other bounds are fixed and, like browsers, clamp rather than fail: elements
nest at most 512 deep (deeper ones become siblings), `@media` blocks 32
deep, `colspan` is clamped to 1000 and `rowspan` to 65534, and column spans
cannot widen a table past 1000 columns more than its cells need. An SVG
image nests at most 256 elements deep (counting `<use>`), has at most 200,000
render nodes and a drawing work budget of about 2 million nodes, path
segments and characters (which cuts off `<use>` fan-out "billion laughs");
the SVG images parsed and painted for one document share a budget of about
16 million, beyond which the conversion fails with `ErrLimitExceeded`.
Malformed fonts cannot make the TrueType parser allocate more than the font
file holds.

## Caching fetched resources and web fonts

A conversion fetches each URL once, but the next conversion fetches it all
over again and decodes every web font again. A long-running service whose
documents share third-party resources (an invoice logo, icons, web fonts)
can keep them in memory with a `Cache`: create it once, with the most memory
it may hold, and give it to every document with the global option
`ResourceCache`. It is safe for any number of concurrent conversions.

```go
// At start-up: up to 64 MiB, shared by every conversion.
var cache = html2pdf.NewCache(64 << 20)

func invoice(ctx context.Context, w io.Writer, html string) error {
	d := html2pdf.New(html2pdf.ResourceCache(cache))
	d.AddHTML(html, html2pdf.BaseURL("https://assets.example.com/"))
	return d.WriteContext(ctx, w)
}

// cache.Stats() reports entries, bytes, hits, misses and decoded fonts;
// cache.Clear() empties the cache.
```

`NewCache` takes options: `CacheTTL(d)` (default 5 minutes for responses
without freshness information), `CacheErrorTTL(d)` (default 10 seconds, `0`
to remember no failures) and `CacheOnly(kinds)` to cache only some of
`CacheImages`, `CacheFonts`, `CacheStyleSheets` and `CacheDecodedFonts`
(default: all).

Measured with 5 ms of latency per response on an Intel i7-8569U
(`BenchmarkCacheFonts`, `BenchmarkCacheImages`):

| Document | No cache | Cache |
|---|---|---|
| Six WOFF2 `@font-face` faces (30–40 KB each) | 20.9 ms | 12.2 ms with only the files cached; 2.1 ms with decoded fonts cached too |
| The same faces given with `PreloadFont` | 11.9 ms | 1.8 ms |
| A logo and eight icons | 16.5 ms | 1.5 ms |
| The same plus a 1200×800 PNG photo | 49.6 ms | 31.3 ms (the rest is decoding and compressing the photo, which is not cached) |

**What is cached:** successful (`200 OK`) responses to the HTTP and HTTPS
requests made for images (`<img>`, CSS backgrounds, SVG images and their
`<image>` elements), `@font-face` fonts and style sheets (`<link
rel=stylesheet>` and `@import`, such as the Google Fonts CSS; the loader sends
the same User-Agent every time, so a style sheet that varies by browser
always comes back the same), plus `@font-face` fonts after decoding and
parsing, keyed by a hash of their bytes. A decoded font is shared between
documents, and each document applies its own `@font-face` family and style to
it. Failures (error statuses and connection failures, but not timeouts,
cancellations, `MaxResourceSize` or blocked addresses) are remembered for the
error TTL, so a dead URL is not requested by every conversion; a remembered
failure is reported exactly like a fresh one. The page, header and footer
HTML, the user style sheet, local files and `data:` URLs are never cached:
local files may change and are cheap to read, and `data:` URLs are already in
memory. A response is cached under the URL that was requested, so a cached
redirect costs no request at all.

**Who sees a cached response:** responses are partitioned by a hash of
everything that can change them or who may see them: basic
authentication (`HTTPUsername`, `HTTPPassword`), custom headers when
`CustomHeaderPropagation` sends them to sub-resources, `Proxy`,
`BypassProxyFor`, the client certificate options (by path), the identity of
the `HTTPTransport`, and `BlockPrivateNetworks`. A conversion only sees the
responses of its own partition, so a response fetched with one user's
credentials is never served to another, and one that a conversion without
the guard fetched from a private address is never served to one with it.
Conversions with an `HTTPTransport` that is not a pointer fetch without the
cache.
`MaxResourceSize`, `LoadErrorHandling`, `LoadMediaErrorHandling`, `NoImages`,
the image pixel limits and the warnings logged behave exactly as without the
cache, and the PDF is byte-for-byte the same. `MaxTotalResourceSize` counts
the bytes a conversion reads, so cache hits do not count against it, and a
failure it causes is never remembered for other conversions.

**Freshness:** responses with `Cache-Control: no-store` or `Vary: *` are not
stored, nor are `Cache-Control: private` ones when credentials (basic
authentication, propagated custom headers, a client certificate or a
custom transport) are in use. A response stays fresh for its `max-age` (less
its `Age`), or else until its `Expires` date, or else for the default TTL. A
stale response with an `ETag` or `Last-Modified` header is revalidated with a
conditional request and reused on `304 Not Modified`; `no-cache` responses
are revalidated on every use. Decoded fonts depend only on their bytes and
never expire, but are evicted like anything else.

**Size:** the cache counts each response body and decoded font plus an
estimate of its bookkeeping, never holds more than its maximum, evicts the
least recently used entries first and does not store an entry larger than
the maximum; a maximum of 0 stores nothing. Concurrent conversions that need
the same uncached URL make one request between them; if that request is
canceled or fails in a way that is not remembered, the others make their
own.

### Shipping web fonts with the service

`PreloadFont(url, data)` answers a document's `@font-face` source `url` (the
absolute URL, without fragment) with `data` instead of fetching it, so a
deployment can ship the fonts its templates use and never depend on the font
host. The font gets the family and style its `@font-face` rule declares, just
as if it had been fetched, and with a `ResourceCache` it is decoded once for
all conversions. A `url` that is not absolute, or `data` that does not start
like a font file, is an invalid option; the font is decoded only when a
document uses it. This differs from `AddFont(path)`, which reads a font file
when it is called (a file it cannot load is reported by `Document.Err`) and
adds it under its own family name for any `font-family` to use, but does not
stop a page's `@font-face` rules from fetching their sources.

```go
//go:embed fonts/lato-regular.woff2
var latoRegular []byte

d := html2pdf.New(
	html2pdf.ResourceCache(cache),
	html2pdf.PreloadFont("https://fonts.gstatic.com/s/lato/v24/S6uyw4BMUTPHjx4wXg.woff2", latoRegular),
)
```

## As a command

`cmd/html2pdf` is a command with the command line of wkhtmltopdf 0.12.6, so
existing wkhtmltopdf invocations keep working, apart from the flags for
features the library does not have, which are accepted and ignored (see
below):

```sh
go install github.com/PaddleHQ/go-html2pdf/cmd/html2pdf@latest

html2pdf -s Letter -T 20mm --footer-center "[page] / [topage]" \
    cover cover.html toc page report.html report.pdf
echo '<h1>Hello</h1>' | html2pdf - - > hello.pdf
```

The grammar is `html2pdf [GLOBAL OPTION]... [OBJECT]... <output file>`, where
an object is `[page] <input>`, `cover <input>` or `toc`, each followed by its
own page options. Page options given before the first object are the
defaults of every object. The last argument is always the output file; an
input of `-` reads HTML from stdin and an output of `-` writes the PDF to
stdout. Short flags (`-s`, `-O`, `-T`, `-B`, `-L`, `-R`, `-q`, `-g`, `-l`,
`-n`, `-p`, `-d`, `-h`, `-H`, `-V`), bundled as wkhtmltopdf allows (`-qg`,
`-gT 20mm`: a flag that takes arguments takes the next words), and every long
flag of `wkhtmltopdf --extended-help` are recognized, with their `--no-x` / `--enable-x` /
`--disable-x` pairs and repeatable flags (`--custom-header`,
`--post`, `--post-file`, `--replace`, `--allow`, `--bypass-proxy-for`).
`--help` and `--version` work as in wkhtmltopdf, and so does
`--read-args-from-stdin`: each line of stdin is a command line, appended to
the arguments given on the real command line and converted in turn, and the
first line that fails ends the run with its status. Lines are split as
wkhtmltopdf splits them, not as a shell does: spaces and tabs separate words,
single and double quotes group them, a backslash escapes the next character
inside quotes and out (`'it\'s'` is `it's`), and a quote left open runs to
the end of the line. An input of `-` is refused in these lines, since stdin
holds the command lines. The library's log goes to stderr: progress
lines named like wkhtmltopdf's but in three steps rather than six, and problems as `Warning: <message>`
followed by `key=value` attributes such as `url.full=…`. `--log-level`
(`none`, `error`, `warn` or `info`, the default) chooses the least severe
message printed, and `--quiet` is `--log-level none`. `--username` and
`--password` set `HTTPUsername` and `HTTPPassword`, so the credentials go
only to the page's host, once it asks for them. `--dump-default-toc-xsl`
exits with an error: the table of contents is generated natively, without
XSL.

Flags for features the library deliberately does not have are **accepted and
ignored**, with a warning on stderr unless `--quiet` (or `--log-level none` or
`error`) is given, so existing command lines keep working: the JavaScript flags
(`--enable-javascript`, `--disable-javascript`/`-n`, `--javascript-delay`,
`--debug-javascript`, `--no-debug-javascript`, `--run-script`,
`--stop-slow-scripts`, `--no-stop-slow-scripts`, `--window-status`),
`--cache-dir`, `--cookie`, `--cookie-jar`, `--enable-plugins`, `--disable-plugins`, `--use-xserver`,
`--proxy-hostname-lookup`, `--checkbox-svg`, `--checkbox-checked-svg`,
`--radiobutton-svg` and `--radiobutton-checked-svg`. `--readme`, `--manpage`
and `--htmldoc` only print a pointer to this README.

Like wkhtmltopdf, the command rejects an unknown flag, a flag with too few
arguments, a flag after the output file, a global option after the first
input and a TOC option outside a `toc` object. Usage errors, and option
values only the library can check (an unknown `--page-size`, say, which
wraps `ErrInvalidOption`), exit with status 1 and a message naming the flag
or option, and so does a failed conversion. As in wkhtmltopdf, a page or
cover that fails to load over HTTP sets the status from its HTTP status,
even when `--load-error-handling` lets the conversion go on: 2 for
`404 Not Found`, 3 for `401 Unauthorized` and 1 for any other, and logs
`Exit with code N due to http error: …` as an error. Interrupting the command (Ctrl-C
or `SIGTERM`), even while it waits on stdin, cancels the conversion, which
leaves no temporary file behind, and the command then dies by the same
signal, so a calling shell loop stops too.

The library's options that wkhtmltopdf does not have are available under
their own flags, except those that take a Go value (`Logger`,
`HTTPTransport`, `FileSystem`, `PreloadFont`, `Location` and `Now`), listed
apart in `html2pdf --help`: `--timeout`,
`--block-private-networks`, `--max-resource-size`, `--base-url` (for HTML read
from stdin), `--cache-size` (bytes of fetched images, fonts and style sheets and of
decoded fonts kept in memory and reused by the later conversions of
`--read-args-from-stdin`), `--font`, `--user-password`, `--owner-password`, `--permissions`
(a comma-separated list such as `print,copy`, or `all` or `none`),
`--encryption` (`aes-256` or `aes-128`), `--compact-pdf`, `--tagged-pdf`, the
metadata flags `--author`, `--subject`, `--keywords`, `--creator`, `--lang` and
`--xmp-metadata`, `--pdfa` (`2b`, `3b` or `none`), `--css-page-rules`,
`--layout-media-queries` (a page option), `--date-format` and `--time-format`
(Go time layouts), and the limits `--max-pages`, `--max-boxes`,
`--max-image-pixels`, `--max-total-image-pixels` and
`--max-total-resource-size`. They are plain rows of the flag table in
`cmd/html2pdf/flags.go`, which is also where the help text comes from.

## Layout of the module

| Package | Role |
|---|---|
| `cmd/html2pdf` | Command-line front end with wkhtmltopdf's command line |
| `html2pdf` (root) | Public API, options, loading, pagination, headers/footers, TOC, outline |
| `internal/dom` | Tolerant HTML parser |
| `internal/css` | CSS parser, selectors, cascade, user-agent style sheet |
| `internal/layout` | Computed styles, box tree, block/inline/float/table/flex layout, painting |
| `internal/bidi` | Unicode Bidirectional Algorithm and Arabic shaping |
| `internal/svg` | SVG parser and vector renderer |
| `internal/font` | TrueType and CFF parsing and subsetting, WOFF/WOFF2 decoding, system font lookup, base-14 metrics |
| `internal/pdf` | PDF writer: pages, fonts, images, gradients, links, outline, form fields, metadata, encryption, object streams, structure tree |

## Testing

```sh
go test ./...
```

## Development

Formatting and vetting, as CI runs them:

```sh
gofmt -s -l .        # must print nothing
go vet ./...
```

Linting uses golangci-lint with the `.golangci.yml` in the root:

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0 run ./...
```

Coverage, measured the way CI does (`requiredCoverage` in `build-config.yaml`
is the minimum):

```sh
go test -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out | tail -1
```

Refactoring must not change the PDF output by a single byte. To check, write
the corpus of PDFs (every fixture under `testdata/layout` and
`testdata/documents` plus inline documents, each under many option sets,
with a fixed clock) before and after the change and compare the directories.
Run both from the same directory, because relative links embed the working
directory. `standard` uses only the built-in fonts; `system` also loads the
machine's fonts, so compare it only between runs on the same machine:

```sh
HTML2PDF_CORPUS_DIR=/tmp/before go test -run TestWriteCorpus -count=1 .
# ... make the change ...
HTML2PDF_CORPUS_DIR=/tmp/after go test -run TestWriteCorpus -count=1 .
diff -r /tmp/before /tmp/after
```

## License

MIT, see [LICENSE](LICENSE). Third-party data included in the module is
listed in [NOTICE](NOTICE).
