package css

import "sync"

// uaCSS is the built-in user-agent stylesheet, modeled on WebKit's
// html.css. Scripting is unavailable, so noscript content is displayed.
const uaCSS = `
html, body, div, p, address, article, aside, blockquote, center, dd, details, dir, dl, dt,
fieldset, figcaption, figure, footer, form, h1, h2, h3, h4, h5, h6, header, hgroup, hr,
legend, listing, main, menu, nav, noscript, ol, optgroup, plaintext, pre, search, section,
summary, ul, xmp { display: block }

head, script, style, title, meta, link, base, template, area, param, datalist, source, track,
noembed, noframes, rp, [hidden], input[type=hidden], dialog:not([open]),
details:not([open]) > :not(summary) { display: none }

body { margin: 8px }

h1 { font-size: 2em; margin: 0.67__qem 0 0.67em; font-weight: bold }
h2 { font-size: 1.5em; margin: 0.83__qem 0 0.83em; font-weight: bold }
h3 { font-size: 1.17em; margin: 1__qem 0 1em; font-weight: bold }
h4 { font-size: 1em; margin: 1.33__qem 0 1.33em; font-weight: bold }
h5 { font-size: 0.83em; margin: 1.67__qem 0 1.67em; font-weight: bold }
h6 { font-size: 0.67em; margin: 2.33__qem 0 2.33em; font-weight: bold }

p { margin: 1__qem 0 }
dl { margin: 1__qem 0 1em }
blockquote { margin: 1__qem 40px 1em }
figure { margin: 1em 40px }
address { font-style: italic }
center { text-align: -webkit-center }
hr { margin: 0.5em auto; border: 1px solid gray; color: gray }

pre, listing, xmp, plaintext { font-family: monospace; white-space: pre; margin: 1__qem 0 }

ul, menu, dir { list-style-type: disc; margin: 1__qem 0 1em; padding-left: 40px }
ol { list-style-type: decimal; margin: 1__qem 0 1em; padding-left: 40px }
li { display: list-item }
ul ul, ul ol, ul menu, ul dir, ol ul, ol ol, ol menu, ol dir, menu ul, menu ol, menu menu,
menu dir, dir ul, dir ol, dir menu, dir dir { margin-top: 0; margin-bottom: 0 }
ol ul, ul ul, menu ul, dir ul { list-style-type: circle }
/* third-level unordered lists use square markers */
ol ol ul, ol ul ul, ol menu ul, ol dir ul, ul ol ul, ul ul ul, ul menu ul, ul dir ul,
menu ol ul, menu ul ul, menu menu ul, menu dir ul, dir ol ul, dir ul ul, dir menu ul, dir dir ul { list-style-type: square }
dd { margin-left: 40px }

cite, em, i, var, dfn { font-style: italic }
b, strong { font-weight: bold }
code, kbd, samp, tt { font-family: monospace }
small { font-size: smaller }
big { font-size: larger }
sub { vertical-align: sub; font-size: smaller }
sup { vertical-align: super; font-size: smaller }
u, ins { text-decoration: underline }
s, strike, del { text-decoration: line-through }
mark { background-color: yellow; color: black }
nobr { white-space: nowrap }
a:link { color: #0000ee; text-decoration: underline }
q::before { content: "“" }
q::after { content: "”" }

table { display: table; border-collapse: separate; border-spacing: 2px; border-color: gray;
	text-indent: 0; box-sizing: border-box }
thead { display: table-header-group; vertical-align: middle; border-color: inherit }
tbody { display: table-row-group; vertical-align: middle; border-color: inherit }
tfoot { display: table-footer-group; vertical-align: middle; border-color: inherit }
tr { display: table-row; vertical-align: inherit; border-color: inherit }
td, th { display: table-cell; vertical-align: inherit; padding: 1px }
th { font-weight: bold; text-align: center }
caption { display: table-caption; text-align: center }
col { display: table-column }
colgroup { display: table-column-group }

img { display: inline }
input, button, select, textarea { display: inline-block }
fieldset { margin: 0 2px; padding: 0.35em 0.75em 0.625em; border: 2px solid #c0c0c0 }
legend { padding: 0 2px }
`

// DefaultUA returns the built-in user-agent stylesheet. The sheet is parsed
// once and shared; it must not be modified.
var DefaultUA = sync.OnceValue(func() *Sheet { return Parse(uaCSS, Options{Media: mediaScreen}) })

// QuirksUA returns the user-agent rules WebKit adds in quirks mode (see
// dom.Node.Quirks): all of QtWebKit's quirks.css. Tables inherit neither
// font settings nor color and alignment: their color is -webkit-text, the
// body's color, and -webkit-auto is start. Add it after DefaultUA, as
// OriginUA, for a quirks document.
var QuirksUA = sync.OnceValue(func() *Sheet {
	return Parse(`img[align=left] { margin-right: 3px }
		img[align=right] { margin-left: 3px }
		table { white-space: normal; line-height: normal; font-weight: normal; font-size: medium;
			font-variant: normal; font-style: normal; color: -webkit-text; text-align: start }
		input:not([type=image]), textarea { box-sizing: border-box }
		form { margin-bottom: 1em }`, Options{Media: mediaScreen})
})
