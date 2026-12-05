package html2pdf

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMetaCharset(t *testing.T) {
	for _, c := range []struct{ name, html, want string }{
		{"charset", `<html><head><meta charset="ISO-8859-2"></head>`, "ISO-8859-2"},
		{"unquoted", `<META CHARSET=koi8-r>`, "koi8-r"},
		{"single quotes and spaces", `<meta  name='x' charset = ' shift_jis ' >`, "shift_jis"},
		{"http-equiv", `<meta http-equiv="Content-Type" content="text/html; charset=windows-1251">`, "windows-1251"},
		{"http-equiv quoted charset", `<meta content='text/html; CHARSET="euc-jp"' http-equiv=content-type>`, "euc-jp"},
		{"content without http-equiv", `<meta content="text/html; charset=big5">`, ""},
		{"utf-16 declared", `<meta charset="utf-16le">`, "utf-8"},
		{"inside a comment", `<!-- <meta charset="koi8-r"> --><meta charset="gbk">`, "gbk"},
		{"unterminated comment", `<!-- <meta charset="koi8-r">`, ""},
		{"empty comment", `<!--><meta charset="gbk">`, "gbk"},
		{"inside an attribute", `<a title='<meta charset="koi8-r">'></a><meta charset=gbk>`, "gbk"},
		{"inside a doctype", `<!DOCTYPE html><meta charset=gbk>`, "gbk"},
		{"metadata is not meta", `<metadata charset="koi8-r"><meta charset=gbk>`, "gbk"},
		{"Kelvin sign is not k", "<meta charset=\"Koi8-r\"><meta charset=gbk>", "gbk"},
		{"long s is not s", "<meta charsſet=\"koi8-r\">", ""},
		{"none", `<p>charset=koi8-r</p>`, ""},
		{"unknown label skipped", `<meta charset="bogus"><meta charset="shift_jis">`, "shift_jis"},
		{"unknown content-type skipped", `<meta http-equiv=content-type content="text/html; charset=bogus"><meta charset=gbk>`, "gbk"},
		{"first attribute counts", `<meta charset="windows-1252" charset="shift_jis">`, "windows-1252"},
		{"in the body", `<body><p>text</p><meta charset=gbk>`, "gbk"},
	} {
		assert.Equal(t, c.want, metaCharset([]byte(c.html)), c.name)
	}
	long := strings.Repeat("<p>text</p>", 20000) + `<meta charset=gbk>`
	assert.Equal(t, "gbk", metaCharset([]byte(long)), "QtWebKit honours a <meta> anywhere")
}

func TestDecodeText(t *testing.T) {
	latin1 := []byte("<meta charset=latin1><p>caf\xe9</p>")
	assert.Equal(t, "<meta charset=latin1><p>café</p>", decodeText(latin1, "", "", true))
	assert.Equal(t, "<!-- <meta charset=koi8-r> --><p>café</p>", decodeText([]byte("<!-- <meta charset=koi8-r> --><p>café</p>"), "", "", true),
		"a commented-out declaration is ignored and UTF-8 is guessed")
	assert.Equal(t, "é", decodeText([]byte("\xe9"), "text/html; charset=iso-8859-1", "utf-8", true), "Content-Type wins")
	assert.Equal(t, "é", decodeText([]byte("\xef\xbb\xbf\xc3\xa9"), "text/html; charset=iso-8859-1", "", true), "a BOM wins")
	assert.Equal(t, "é", decodeText([]byte("\xe9"), "", "latin1", false), "the Encoding default")
	assert.Equal(t, "<meta charset=latin1>é", decodeText([]byte("<meta charset=latin1>\xe9"), "text/html; charset=bogus", "", true),
		"an unknown Content-Type charset is ignored")
}

// Every WHATWG label of UTF-16 found by the prescan means UTF-8, and
// x-user-defined means windows-1252, as the HTML prescan says.
func TestMetaCharsetLabelCorrections(t *testing.T) {
	for _, label := range []string{"utf-16", "utf-16le", "UTF-16BE", "unicode", "ucs-2", "csunicode", "iso-10646-ucs-2", "unicodefffe"} {
		meta := `<meta charset="` + label + `">`
		assert.Equal(t, meta+"<p>Hello café</p>", decodeText([]byte(meta+"<p>Hello caf\xc3\xa9</p>"), "", "", true), label)
	}
	assert.Equal(t, `<meta charset="x-user-defined"><p>café</p>`,
		decodeText([]byte("<meta charset=\"x-user-defined\"><p>caf\xe9</p>"), "", "", true))
}
