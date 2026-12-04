package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	secretTitle = "Secret Title – é"
	secretURI   = "https://example.com/secret?q=1"
	secretText  = "Confidential text"
	secretValue = "field value"
)

// secureDoc builds a document with every kind of string the writer
// produces: Info, /Lang, an outline title, a link URI, a destination, form
// field values and appearance strings, CIDSystemInfo and XMP.
func secureDoc(t testing.TB) *Document {
	t.Helper()
	d := New()
	d.Info = Info{
		Title: secretTitle, Author: "Ann Author", Creator: "test", Producer: "go-html2pdf",
		Created: time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC), Lang: "en-GB",
	}
	d.SetXMP(true)
	p := d.AddPage(300, 300)
	p.DrawText(font.Standard("Helvetica"), 12, 20, 40, secretText, 0, 0)
	if face := sansFace(400, false); face != nil {
		p.DrawText(face, 12, 20, 60, "Embedded Wörld", 0, 0)
	}
	p.LinkURI(20, 80, 100, 12, secretURI)
	p.LinkGoTo(20, 100, 100, 12, 1, 50)
	p.TextField("name", secretValue, 20, 120, 120, 20, 10, false)
	p.Checkbox("agree", true, 20, 150, 12, 12)
	d.AddPage(300, 300).DrawText(font.Standard("Helvetica"), 12, 20, 40, "Page two", 0, 0)
	ch := d.AddOutline(nil, "Chapter «one»", 0, 0)
	d.AddOutline(ch, "Section", 1, 50)
	return d
}

type secureCase struct {
	name         string
	enc          Encryption
	uncompressed bool
}

func TestEncryptionRoundTrip(t *testing.T) {
	cases := []secureCase{
		{name: "aes256", enc: Encryption{UserPassword: "user pässwörd ✓", OwnerPassword: "owner", Permissions: PermPrint | PermAccessibility}},
		{name: "aes256-uncompressed", enc: Encryption{UserPassword: "u", OwnerPassword: "o"}, uncompressed: true},
		{name: "aes128", enc: Encryption{UserPassword: "user €", OwnerPassword: "owner", Permissions: PermCopy | PermPrintHighQuality | PermPrint, AES128: true}},
		{name: "aes128-uncompressed", enc: Encryption{UserPassword: "u", OwnerPassword: "o", Permissions: PermAnnotate | PermFillForms, AES128: true}, uncompressed: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := secureDoc(t)
			require.NoError(t, d.SetEncryption(&c.enc))
			d.SetCompression(!c.uncompressed)
			data := render(t, d)
			content := make([][]byte, 0, len(d.pages))
			for _, p := range d.pages {
				content = append(content, p.buf.Bytes())
			}
			checkSecure(t, data, c, content)
		})
	}
}

func checkSecure(t *testing.T, data []byte, c secureCase, content [][]byte) {
	t.Helper()
	wantVersion := "1.7"
	if c.enc.AES128 {
		wantVersion = "1.6"
	}
	assert.True(t, bytes.HasPrefix(data, []byte("%PDF-"+wantVersion+"\n")), "header %q, want %s", data[:8], wantVersion)
	for _, plain := range []string{"Secret Title", "example.com", secretText, secretValue, "Ann Author", "Chapter", "(Adobe)", "(Identity)", "Helv 10 Tf", "D:2024", "en-GB", "<x:xmpmeta"} {
		assert.False(t, bytes.Contains(data, []byte(plain)), "plaintext %q found in the encrypted file", plain)
	}

	_, err := openPDF(data, "wrong")
	assert.ErrorIs(t, err, errBadPassword, "wrong password")
	_, err = openPDF(data, "")
	assert.ErrorIs(t, err, errBadPassword, "empty password")
	owner, err := openPDF(data, c.enc.OwnerPassword)
	require.NoError(t, err, "owner password")
	user, err := openPDF(data, c.enc.UserPassword)
	require.NoError(t, err, "user password")
	assert.True(t, owner.owner, "the owner password is the owner")
	assert.False(t, user.owner, "the user password is not the owner")
	assert.Equal(t, owner.key, user.key, "the owner and user passwords give different file keys")
	assert.Equal(t, 0xFFFFF0C0|c.enc.Permissions, user.permissions(), "/P")
	id, ok := user.trailer["ID"].([]any)
	assert.True(t, ok && len(id) == 2 && len(id[0].(rString)) == 16, "trailer /ID: %v", user.trailer["ID"])

	for _, r := range []*reader{user, owner} {
		checkSecureContent(t, r, c, content)
	}
}

func checkSecureContent(t *testing.T, r *reader, c secureCase, content [][]byte) {
	t.Helper()
	// Every object decrypts: unencrypted strings or streams fail.
	for _, n := range r.numbers() {
		o, err := r.object(n)
		require.NoError(t, err, "object %d", n)
		if _, ok := o.val.(*rStream); ok && n != r.encID {
			_, err := r.streamData(n)
			assert.NoError(t, err, "stream %d", n)
		}
	}

	info := r.dict(r.trailer["Info"])
	assert.Equal(t, secretTitle, textOf(info["Title"]), "Info title")
	assert.Equal(t, "Ann Author", textOf(info["Author"]), "Info author")
	assert.Equal(t, "D:20240506070809+00'00'", textOf(info["CreationDate"]), "Info date")
	cat := r.dict(r.trailer["Root"])
	assert.Equal(t, "en-GB", textOf(cat["Lang"]), "/Lang")
	if !c.enc.AES128 {
		ext := r.dict(cat["Extensions"])["ADBE"].(rDict)
		assert.Equal(t, rName("1.7"), ext["BaseVersion"], "/Extensions")
		assert.InDelta(t, 8.0, ext["ExtensionLevel"], 1e-9, "/Extensions")
	}
	assert.Equal(t, "/Helv 0 Tf 0 g", textOf(r.dict(cat["AcroForm"])["DA"]), "AcroForm /DA")
	outlines := r.dict(cat["Outlines"])
	first := r.dict(outlines["First"])
	assert.Equal(t, "Chapter «one»", textOf(first["Title"]), "outline title")
	assert.Equal(t, "Section", textOf(r.dict(first["First"])["Title"]), "nested outline title")
	xmp, err := r.streamData(int(cat["Metadata"].(rRef)))
	assert.NoError(t, err, "XMP")
	assert.True(t, bytes.Contains(xmp, []byte("<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">"+secretTitle)), "XMP %q", xmp)

	pages := r.resolve(r.dict(cat["Pages"])["Kids"]).([]any)
	require.Len(t, pages, len(content), "pages")
	for i, pr := range pages {
		pg := r.dict(pr)
		got, err := r.streamData(int(pg["Contents"].(rRef)))
		assert.NoError(t, err, "page %d content", i)
		assert.Equal(t, content[i], got, "page %d content", i)
	}
	var uri, field, da string
	for _, a := range r.resolve(r.dict(pages[0])["Annots"]).([]any) {
		ad := r.dict(a)
		if action, ok := ad["A"].(rDict); ok {
			uri = textOf(action["URI"])
		}
		if ad["FT"] == rName("Tx") {
			field, da = textOf(ad["V"]), textOf(ad["DA"])
			assert.Equal(t, "name", textOf(ad["T"]), "field /T")
			assert.Equal(t, secretValue, textOf(ad["DV"]), "field /DV")
		}
	}
	assert.Equal(t, secretURI, uri, "URI")
	assert.Equal(t, secretValue, field, "field")
	assert.Equal(t, "/Helv 10 Tf 0 g", da, "DA")
	for _, n := range r.numbers() {
		if d := r.dict(rRef(n)); d["Subtype"] == rName("CIDFontType2") || d["Subtype"] == rName("CIDFontType0") {
			si := d["CIDSystemInfo"].(rDict)
			assert.Equal(t, "Adobe", textOf(si["Registry"]), "CIDSystemInfo registry")
			assert.Equal(t, "Identity", textOf(si["Ordering"]), "CIDSystemInfo ordering")
		}
	}
}

func TestEncryptionKeysAreFresh(t *testing.T) {
	build := func() []byte {
		d := secureDoc(t)
		require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u"}))
		return render(t, d)
	}
	a, b := build(), build()
	assert.False(t, bytes.Equal(a, b), "two encrypted renderings are identical: keys and IVs must be random")
	ra, _ := openPDF(a, "u")
	rb, _ := openPDF(b, "u")
	if assert.NotNil(t, ra, "file keys must differ between documents") && assert.NotNil(t, rb, "file keys must differ between documents") {
		assert.NotEqual(t, ra.key, rb.key, "file keys must differ between documents")
	}
}

func TestEncryptionPasswords(t *testing.T) {
	// An empty user password opens the document; the random owner password
	// is not the empty string, so the result is restricted.
	for _, aes128 := range []bool{false, true} {
		d := secureDoc(t)
		require.NoError(t, d.SetEncryption(&Encryption{Permissions: PermPrint, AES128: aes128}))
		r, err := openPDF(render(t, d), "")
		require.NoError(t, err, "aes128=%v", aes128)
		assert.False(t, r.owner, "aes128=%v: the empty password must not be the owner password", aes128)
		assert.Equal(t, PermPrint, r.permissions()&PermAll, "aes128=%v: /P %#x", aes128, r.permissions())

		// A user password only: the owner password is random, not the
		// user password.
		d = secureDoc(t)
		require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "only", AES128: aes128}))
		r, err = openPDF(render(t, d), "only")
		if assert.NoError(t, err, "aes128=%v: user-only password", aes128) {
			assert.False(t, r.owner, "aes128=%v: user-only password", aes128)
		}
	}

	// Revision 6 truncates passwords to 127 bytes.
	long := strings.Repeat("x", 127)
	d := secureDoc(t)
	require.NoError(t, d.SetEncryption(&Encryption{UserPassword: long + "ignored", OwnerPassword: "o"}))
	_, err := openPDF(render(t, d), long)
	assert.NoError(t, err, "127-byte prefix")
	// Revision 4 truncates to 32 bytes.
	d = secureDoc(t)
	require.NoError(t, d.SetEncryption(&Encryption{UserPassword: strings.Repeat("y", 32) + "ignored", OwnerPassword: "o", AES128: true}))
	_, err = openPDF(render(t, d), strings.Repeat("y", 32))
	assert.NoError(t, err, "32-byte prefix")
	// Revision 4 cannot encode characters outside PDFDocEncoding.
	d = secureDoc(t)
	err = d.SetEncryption(&Encryption{UserPassword: "✓", AES128: true})
	assert.ErrorIs(t, err, errPasswordEncoding, "unencodable revision 4 password")
}

func TestEncryptionPermissionBits(t *testing.T) {
	bits := map[string]uint32{
		"print": PermPrint, "modify": PermModify, "copy": PermCopy, "annotate": PermAnnotate,
		"fill": PermFillForms, "access": PermAccessibility, "assemble": PermAssemble, "hq": PermPrintHighQuality,
	}
	want := map[string]int{"print": 3, "modify": 4, "copy": 5, "annotate": 6, "fill": 9, "access": 10, "assemble": 11, "hq": 12}
	for k, b := range bits {
		assert.Equal(t, uint32(1)<<(want[k]-1), b, "%s is bit %d", k, want[k])
	}
	for _, perms := range []uint32{0, PermAll, PermPrint | PermCopy, 0xFFFFFFFF} {
		for _, aes128 := range []bool{false, true} {
			d := New()
			d.AddPage(10, 10)
			require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u", Permissions: perms, AES128: aes128}))
			r, err := openPDF(render(t, d), "u") // validates /Perms for revision 6
			require.NoError(t, err)
			p := r.permissions()
			assert.Equal(t, perms&PermAll, p&PermAll, "perms %#x aes128=%v: /P %#x", perms, aes128, p)
			assert.Equal(t, uint32(0xFFFFF0C0), p&^PermAll, "perms %#x aes128=%v: /P %#x", perms, aes128, p)
			assert.Negative(t, int32(p), "/P must be negative")
		}
	}
}

func TestEncryptionPDFA(t *testing.T) {
	d := New()
	d.AddPage(10, 10)
	require.NoError(t, d.SetPDFA(2))
	require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u"}))
	assert.ErrorIs(t, d.PDFAProblem(), errEncryptPDFA, "PDFAProblem with encryption")
	_, err := d.WriteTo(&bytes.Buffer{})
	assert.ErrorIs(t, err, errEncryptPDFA, "PDF/A with encryption")

	require.NoError(t, d.SetEncryption(nil))
	require.NoError(t, d.PDFAProblem(), "PDFAProblem after dropping the encryption")
	_, err = d.WriteTo(&bytes.Buffer{})
	assert.NoError(t, err, "WriteTo after a rejected option")
}

func TestEncryptionOptionsChecked(t *testing.T) {
	d := New()
	d.AddPage(10, 10)
	err := d.SetEncryption(&Encryption{UserPassword: "u", OwnerPassword: "✓", AES128: true})
	require.ErrorIs(t, err, errPasswordEncoding, "unencodable AES-128 password")
	assert.ErrorContains(t, err, "owner password")
	assert.Nil(t, d.encryption, "a rejected setting is kept")

	require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u", AES128: true}), "corrected password")
	_, err = d.WriteTo(&bytes.Buffer{})
	assert.NoError(t, err)
}

// TestObjBufEncryptsForItsObject checks that a string token built for an
// object decrypts with that object's key and not with another's.
func TestObjBufEncryptsForItsObject(t *testing.T) {
	d := New()
	require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u", AES128: true}))
	enc := newEncryptor(d.encryption)
	w := &pdfWriter{enc: enc}
	secret := []byte("secret")
	tok := (&objBuf{w: w, id: 5}).str(secret)
	raw, err := hex.DecodeString(strings.Trim(tok, "<>"))
	require.NoError(t, err, "string token %q", tok)

	r := &reader{key: enc.key, rev: 4}
	got, err := r.decrypt(5, raw)
	require.NoError(t, err)
	assert.Equal(t, secret, got, "own object's key")
	other, err := r.decrypt(6, raw)
	assert.True(t, err != nil || !bytes.Equal(other, secret), "another object's key must not decrypt the string")

	plain := &objBuf{w: &pdfWriter{}, id: 5}
	assert.Equal(t, "(secret)", plain.str(secret), "unencrypted document")
}

// TestEncryptedDocumentStringsDecrypt checks that every string of every
// object decrypts with the key of the object it is in.
func TestEncryptedDocumentStringsDecrypt(t *testing.T) {
	for _, aes128 := range []bool{false, true} {
		d := secureDoc(t)
		require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u", AES128: aes128}))
		r, err := openPDF(render(t, d), "u")
		require.NoError(t, err, "aes128=%v", aes128)
		total := 0
		for _, n := range r.numbers() {
			if n == r.encID {
				continue
			}
			o, err := r.object(n)
			require.NoError(t, err, "aes128=%v object %d", aes128, n)
			total += countStrings(o.val)
		}
		assert.Greater(t, total, 15, "aes128=%v: strings found", aes128)
	}
}

func countStrings(v any) int {
	n := 0
	switch x := v.(type) {
	case rString:
		n = 1
	case []any:
		for _, e := range x {
			n += countStrings(e)
		}
	case rDict:
		for _, e := range x {
			n += countStrings(e)
		}
	case *rStream:
		n = countStrings(x.dict)
	}
	return n
}

// TestHash2BSelfConsistent checks Algorithm 2.B is stable and depends on
// every input; TestHash2BMatchesSpecReading checks its value.
func TestHash2BSelfConsistent(t *testing.T) {
	// hash2B must depend on every input and be stable.
	a := hash2B([]byte("pw"), []byte("12345678"), nil)
	require.Equal(t, a, hash2B([]byte("pw"), []byte("12345678"), nil), "hash2B is not stable")
	require.Len(t, a, 32, "hash2B is not stable")
	for _, other := range [][]byte{
		hash2B([]byte("pW"), []byte("12345678"), nil),
		hash2B([]byte("pw"), []byte("12345679"), nil),
		hash2B([]byte("pw"), []byte("12345678"), make([]byte, 48)),
	} {
		assert.NotEqual(t, a, other, "hash2B ignores an input")
	}
}

// refHash2B is Algorithm 2.B of ISO 32000-2 as the spec words it, with the
// first 16 bytes of E as a big integer where hash2B sums its bytes.
func refHash2B(pw, salt, udata []byte) []byte {
	first := sha256.Sum256(append(append(append([]byte(nil), pw...), salt...), udata...))
	k := first[:]
	for done := 1; ; done++ {
		unit := append(append(append([]byte(nil), pw...), k...), udata...)
		k1 := bytes.Repeat(unit, 64)
		block, err := aes.NewCipher(k[:16])
		if err != nil {
			panic(err)
		}
		e := make([]byte, len(k1))
		cipher.NewCBCEncrypter(block, k[16:32]).CryptBlocks(e, k1)
		switch new(big.Int).Mod(new(big.Int).SetBytes(e[:16]), big.NewInt(3)).Int64() {
		case 0:
			s := sha256.Sum256(e)
			k = s[:]
		case 1:
			s := sha512.Sum384(e)
			k = s[:]
		default:
			s := sha512.Sum512(e)
			k = s[:]
		}
		if done >= 64 && int(e[len(e)-1]) <= done-32 {
			return k[:32]
		}
	}
}

func TestHash2BMatchesSpecReading(t *testing.T) {
	udata := bytes.Repeat([]byte{0x5A}, 48)
	for _, c := range []struct{ pw, salt, udata []byte }{
		{nil, []byte("12345678"), nil},
		{[]byte("user"), []byte("abcdefgh"), nil},
		{[]byte("owner pässwörd"), []byte("\x00\x01\x02\x03\x04\x05\x06\x07"), udata},
		{bytes.Repeat([]byte("x"), 127), []byte("ZZZZZZZZ"), udata},
	} {
		assert.Equal(t, refHash2B(c.pw, c.salt, c.udata), hash2B(c.pw, c.salt, c.udata), "pw %q", c.pw)
	}
}
