package pdf

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // MD5 is mandated by the revision 4 security handler (ISO 32000-1 7.6.2 and 7.6.3, Algorithms 1, 2, 3 and 5)
	"crypto/rand"
	"crypto/rc4" //nolint:gosec // RC4 is mandated by revision 4 key derivation (ISO 32000-1 7.6.3.4, Algorithms 3 and 5); never used for content
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
)

// Encryption configures password protection with the PDF Standard security
// handler. Every string and stream of the document is encrypted with AES:
// AES-256 (revision 6, ISO 32000-2) by default, or AES-128 (revision 4,
// PDF 1.6) when AES128 is set. RC4 is not supported.
//
// The user password opens the document with the operations in Permissions
// allowed; the owner password opens it without restrictions. An empty user
// password lets anyone open the document. An empty owner password is
// replaced by a random one nobody knows, so the restrictions cannot be
// lifted by typing a password (they remain advisory: see Permissions).
//
// Revision 6 passwords are UTF-8, truncated to 127 bytes; SASLprep
// normalization (RFC 4013) is not applied, so passwords should be in a
// normalized form (NFC) and free of the characters SASLprep maps or
// prohibits. Revision 4 passwords are PDFDocEncoded and truncated to 32
// bytes; characters outside PDFDocEncoding are an error.
//
// The XMP metadata stream, when present, is encrypted like every other
// stream (/EncryptMetadata true).
type Encryption struct {
	UserPassword, OwnerPassword string
	// Permissions holds the /P bits of the operations allowed with the
	// user password: PermPrint, PermModify and so on.
	Permissions uint32
	AES128      bool
}

// Permission bits of the /P entry (ISO 32000-1, table 22), as bit masks.
const (
	PermPrint            uint32 = 1 << 2  // bit 3: print
	PermModify           uint32 = 1 << 3  // bit 4: modify contents
	PermCopy             uint32 = 1 << 4  // bit 5: copy or extract text and graphics
	PermAnnotate         uint32 = 1 << 5  // bit 6: add annotations, fill forms
	PermFillForms        uint32 = 1 << 8  // bit 9: fill form fields
	PermAccessibility    uint32 = 1 << 9  // bit 10: extract for accessibility
	PermAssemble         uint32 = 1 << 10 // bit 11: insert, rotate, delete pages
	PermPrintHighQuality uint32 = 1 << 11 // bit 12: print at full quality
	PermAll                     = PermPrint | PermModify | PermCopy | PermAnnotate | PermFillForms |
		PermAccessibility | PermAssemble | PermPrintHighQuality
)

// SetEncryption turns password protection on with the given settings, or
// off with nil. It fails, and keeps the previous setting, when an AES-128
// password has a character outside PDFDocEncoding. Encryption cannot be
// combined with PDF/A (see PDFAProblem).
func (d *Document) SetEncryption(e *Encryption) error {
	if e == nil {
		d.encryption = nil
		return nil
	}
	s := &encryption{Encryption: *e}
	if !e.AES128 {
		s.user, s.owner = utf8Password(e.UserPassword), utf8Password(e.OwnerPassword)
		d.encryption = s
		return nil
	}
	var err error
	if s.user, err = pdfDocPassword(e.UserPassword); err != nil {
		return fmt.Errorf("%w in the user password", err)
	}
	if s.owner, err = pdfDocPassword(e.OwnerPassword); err != nil {
		return fmt.Errorf("%w in the owner password", err)
	}
	d.encryption = s
	return nil
}

// encryption is a setting of SetEncryption with its passwords encoded for
// its revision.
type encryption struct {
	Encryption
	user, owner []byte
}

// encryptor encrypts the strings and streams of one document.
type encryptor struct {
	rev   int    // 4 (AES-128) or 6 (AES-256)
	key   []byte // the file encryption key
	block cipher.Block
	id    []byte // first element of the trailer /ID, used by revision 4
	dict  string // the encryption dictionary
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("pdf: crypto/rand failed: " + err.Error()) // never happens since Go 1.24
	}
	return b
}

// permissionValue is /P: the allowed operations plus the bits that must be
// set (7, 8 and 13–32), as a 32-bit two's complement number.
func permissionValue(perms uint32) uint32 {
	return 0xFFFFF0C0 | perms&PermAll
}

// newEncryptor returns the encryptor of a document with encryption e. An
// empty owner password is replaced by a random one.
func newEncryptor(e *encryption) *encryptor {
	owner := e.owner
	if len(owner) == 0 {
		owner = randomBytes(32)
	}
	p := permissionValue(e.Permissions)
	if e.AES128 {
		return newR4Encryptor(e.user, owner, p)
	}
	return newR6Encryptor(e.user, owner, p)
}

// newR4Encryptor sets up revision 4, AES-128 (ISO 32000-1 7.6.3).
func newR4Encryptor(user, owner []byte, p uint32) *encryptor {
	enc := &encryptor{rev: 4, id: randomBytes(16)}
	o := r4OwnerHash(owner, user)
	enc.key = r4FileKey(user, o, p, enc.id)
	u := r4UserHash(enc.key, enc.id)
	enc.dict = fmt.Sprintf("<< /Filter /Standard /V 4 /R 4 /Length 128"+
		" /CF << /StdCF << /Type /CryptFilter /CFM /AESV2 /AuthEvent /DocOpen /Length 16 >> >>"+
		" /StmF /StdCF /StrF /StdCF /O %s /U %s /P %d /EncryptMetadata true >>",
		hexString(o), hexString(u), int32(p))
	return enc
}

// newR6Encryptor sets up revision 6, AES-256 (ISO 32000-2 7.6.4).
func newR6Encryptor(user, owner []byte, p uint32) *encryptor {
	enc := &encryptor{rev: 6, id: randomBytes(16), key: randomBytes(32)}
	u, ue := r6Hashes(enc.key, user, nil)
	o, oe := r6Hashes(enc.key, owner, u)
	perms := make([]byte, 16)
	binary.LittleEndian.PutUint32(perms, p)
	copy(perms[4:], "\xFF\xFF\xFF\xFFTadb")
	copy(perms[12:], randomBytes(4))
	enc.block, _ = aes.NewCipher(enc.key)
	enc.block.Encrypt(perms, perms) // ECB: a single block
	enc.dict = fmt.Sprintf("<< /Filter /Standard /V 5 /R 6 /Length 256"+
		" /CF << /StdCF << /Type /CryptFilter /CFM /AESV3 /AuthEvent /DocOpen /Length 32 >> >>"+
		" /StmF /StdCF /StrF /StdCF /O %s /U %s /OE %s /UE %s /P %d /Perms %s /EncryptMetadata true >>",
		hexString(o), hexString(u), hexString(oe), hexString(ue), int32(p), hexString(perms))
	return enc
}

// encrypt returns data encrypted for object id: a random 16-byte IV
// followed by the AES-CBC encryption of data with PKCS#7 padding.
func (e *encryptor) encrypt(id int, data []byte) []byte {
	block := e.block
	if e.rev == 4 {
		block, _ = aes.NewCipher(e.objectKey(id))
	}
	pad := aes.BlockSize - len(data)%aes.BlockSize
	out := make([]byte, aes.BlockSize+len(data)+pad)
	copy(out, randomBytes(aes.BlockSize))
	copy(out[aes.BlockSize:], data)
	for i := len(out) - pad; i < len(out); i++ {
		out[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, out[:aes.BlockSize]).CryptBlocks(out[aes.BlockSize:], out[aes.BlockSize:])
	return out
}

// objectKey is the revision 4 key of an object (Algorithm 1 with the AES
// salt); generation numbers are always 0.
func (e *encryptor) objectKey(id int) []byte {
	h := md5.New() //nolint:gosec // object key derivation, ISO 32000-1 7.6.2 Algorithm 1 (with the AES salt)
	h.Write(e.key)
	h.Write([]byte{byte(id), byte(id >> 8), byte(id >> 16), 0, 0})
	h.Write([]byte("sAlT"))
	return h.Sum(nil)
}

// ---- revision 6 (AES-256) ----

// utf8Password prepares a revision 6 password: its UTF-8 bytes truncated
// to 127 bytes (without SASLprep).
func utf8Password(s string) []byte {
	b := []byte(s)
	if len(b) > 127 {
		b = b[:127]
	}
	return b
}

// r6Hashes returns the /U or /O value for password pw (48 bytes: hash,
// validation salt, key salt) and the /UE or /OE value (the file key
// encrypted with the key-salt hash). udata is empty for the user password
// and the 48-byte /U for the owner password.
func r6Hashes(fileKey, pw, udata []byte) (h, encKey []byte) {
	salts := randomBytes(16)
	h = append(hash2B(pw, salts[:8], udata), salts...)
	block, _ := aes.NewCipher(hash2B(pw, salts[8:], udata))
	encKey = make([]byte, 32)
	// ISO 32000-2 7.6.4.4, Algorithm 8 step b and Algorithm 9 step b: the
	// file key is encrypted with AES-256 in CBC mode, no padding and a zero IV.
	iv := make([]byte, aes.BlockSize)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(encKey, fileKey) //nolint:gosec // zero IV mandated for /UE and /OE (see above)
	return h, encKey
}

// hash2B is Algorithm 2.B of ISO 32000-2: the iterated SHA-256/384/512
// hash of a password with a salt and, for the owner password, /U.
func hash2B(pw, salt, udata []byte) []byte {
	h := sha256.New()
	h.Write(pw)
	h.Write(salt)
	h.Write(udata)
	k := h.Sum(nil)
	hashes := [3]hash.Hash{sha256.New(), sha512.New384(), sha512.New()}
	var k1, e []byte
	for round := 1; ; round++ {
		seq := len(pw) + len(k) + len(udata)
		k1 = k1[:0]
		for range 64 {
			k1 = append(append(append(k1, pw...), k...), udata...)
		}
		if cap(e) < 64*seq {
			e = make([]byte, 64*seq)
		}
		e = e[:64*seq]
		block, _ := aes.NewCipher(k[:16])
		cipher.NewCBCEncrypter(block, k[16:32]).CryptBlocks(e, k1)
		// The first 16 bytes of E as a big-endian number modulo 3 equal
		// the sum of those bytes modulo 3, as 256 ≡ 1 (mod 3).
		sum := 0
		for _, c := range e[:16] {
			sum += int(c)
		}
		hh := hashes[sum%3]
		hh.Reset()
		hh.Write(e)
		k = hh.Sum(nil)
		if round >= 64 && int(e[len(e)-1]) <= round-32 {
			break
		}
	}
	return k[:32]
}

// ---- revision 4 (AES-128) ----

// passwordPad pads revision 2–4 passwords (Algorithm 2, step a).
var passwordPad = []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08" +
	"\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")

// pdfDocCodes maps the characters PDFDocEncoding does not place at their
// Latin-1 code to their codes (ISO 32000-1, Annex D.2).
var pdfDocCodes = map[rune]byte{
	'\u02D8': 0x18, '\u02C7': 0x19, '\u02C6': 0x1A, '\u02D9': 0x1B, '\u02DD': 0x1C, '\u02DB': 0x1D, '\u02DA': 0x1E, '\u02DC': 0x1F,
	'\u2022': 0x80, '\u2020': 0x81, '\u2021': 0x82, '\u2026': 0x83, '\u2014': 0x84, '\u2013': 0x85, '\u0192': 0x86, '\u2044': 0x87,
	'\u2039': 0x88, '\u203A': 0x89, '\u2212': 0x8A, '\u2030': 0x8B, '\u201E': 0x8C, '\u201C': 0x8D, '\u201D': 0x8E, '\u2018': 0x8F,
	'\u2019': 0x90, '\u201A': 0x91, '\u2122': 0x92, '\uFB01': 0x93, '\uFB02': 0x94, '\u0141': 0x95, '\u0152': 0x96, '\u0160': 0x97,
	'\u0178': 0x98, '\u017D': 0x99, '\u0131': 0x9A, '\u0142': 0x9B, '\u0153': 0x9C, '\u0161': 0x9D, '\u017E': 0x9E, '\u20AC': 0xA0,
}

// pdfDocPassword encodes a revision 4 password in PDFDocEncoding,
// truncated to 32 bytes.
func pdfDocPassword(s string) ([]byte, error) {
	var b []byte
	for _, r := range s {
		switch c, ok := pdfDocCodes[r]; {
		case ok:
			b = append(b, c)
		case r == '\t', r == '\n', r == '\r', r >= 0x20 && r < 0x7F, r >= 0xA1 && r <= 0xFF && r != 0xAD:
			b = append(b, byte(r))
		default:
			return nil, fmt.Errorf("%w: %q", errPasswordEncoding, r)
		}
	}
	if len(b) > 32 {
		b = b[:32]
	}
	return b, nil
}

func padPassword(pw []byte) []byte {
	return append(append([]byte(nil), pw...), passwordPad[:32-len(pw)]...)
}

// rc4Rounds encrypts data with key and then with key XOR 1 … key XOR 19
// (Algorithms 3 and 5, revision 3 and later). RC4 is used only here, where
// revision 4 key derivation requires it, never to encrypt content.
func rc4Rounds(key, data []byte) []byte {
	out := append([]byte(nil), data...)
	k := make([]byte, len(key))
	for i := range 20 {
		for j := range key {
			k[j] = key[j] ^ byte(i)
		}
		c, _ := rc4.NewCipher(k) //nolint:gosec // ISO 32000-1 7.6.3.4, Algorithm 3 steps f-g and Algorithm 5 steps d-e
		c.XORKeyStream(out, out)
	}
	return out
}

// r4OwnerHash is Algorithm 3: the /O value.
func r4OwnerHash(owner, user []byte) []byte {
	sum := md5.Sum(padPassword(owner)) //nolint:gosec // ISO 32000-1 7.6.3.4, Algorithm 3 step b
	for range 50 {
		sum = md5.Sum(sum[:]) //nolint:gosec // ISO 32000-1 7.6.3.4, Algorithm 3 step c
	}
	return rc4Rounds(sum[:16], padPassword(user))
}

// r4FileKey is Algorithm 2: the file encryption key, with metadata
// encrypted.
func r4FileKey(user, o []byte, p uint32, id []byte) []byte {
	h := md5.New() //nolint:gosec // ISO 32000-1 7.6.3.3, Algorithm 2 steps b-g
	h.Write(padPassword(user))
	h.Write(o)
	h.Write(binary.LittleEndian.AppendUint32(nil, p))
	h.Write(id)
	key := h.Sum(nil)
	for range 50 {
		s := md5.Sum(key[:16]) //nolint:gosec // ISO 32000-1 7.6.3.3, Algorithm 2 step h
		key = s[:]
	}
	return key[:16]
}

// r4UserHash is Algorithm 5: the /U value, padded with 16 arbitrary bytes.
func r4UserHash(key, id []byte) []byte {
	h := md5.New() //nolint:gosec // ISO 32000-1 7.6.3.4, Algorithm 5 step b
	h.Write(passwordPad)
	h.Write(id)
	return append(rc4Rounds(key, h.Sum(nil)), make([]byte, 16)...)
}

// ---- strings ----

// objBuf builds the strings of one object. It exists only inside
// objectWith, which ties it to the object being written, so a string cannot
// be encrypted for the wrong object. Strings of content streams use literal
// and textString instead.
type objBuf struct {
	w  *pdfWriter
	id int
	// enc is set when the object is written on its own in an encrypted file.
	// Objects packed into an object stream are protected by encrypting the
	// whole stream, so their strings stay plain.
	enc bool
}

// str returns b as a string token, encrypted when the document is.
func (o *objBuf) str(b []byte) string {
	if !o.enc {
		return literal(b)
	}
	return hexString(o.w.enc.encrypt(o.id, b))
}

// text is str for a text string (see textString).
func (o *objBuf) text(s string) string {
	if !o.enc {
		return textString(s)
	}
	return hexString(o.w.enc.encrypt(o.id, textBytes(s)))
}

// objectWith writes object id with the body returned by build.
func (w *pdfWriter) objectWith(id int, build func(o *objBuf) string) {
	w.object(id, build(&objBuf{w: w, id: id, enc: w.enc != nil && !w.packs(id)}))
}

// errPasswordEncoding is returned, followed by the character, for an AES-128
// password with a character outside PDFDocEncoding.
var errPasswordEncoding = errors.New("pdf: AES-128 passwords must be in PDFDocEncoding (use AES-256)")

// errEncryptPDFA is returned when encryption and PDF/A are combined.
var errEncryptPDFA = errors.New("pdf: PDF/A does not allow encryption")
