package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// A small, independent PDF reader for tests: it parses the cross-reference
// table or stream, object streams and the Standard security handler
// (revisions 4 and 6), and decrypts strings and streams.

type (
	rName   string
	rString []byte
	rRef    int
	rDict   map[string]any
	rStream struct {
		dict rDict
		raw  []byte // as stored in the file (still encrypted)
	}
)

type rObj struct {
	val      any
	inObjStm bool
}

type reader struct {
	data    []byte
	trailer rDict
	xref    map[int][3]int64 // object number -> type, field 2, field 3
	xrefStm bool             // the cross-reference is a stream
	encID   int
	enc     rDict
	key     []byte
	rev     int
	owner   bool // authenticated with the owner password
	cache   map[int]rObj
}

var errBadPassword = errors.New("incorrect password")

// ---- lexing and parsing ----

type lexer struct {
	b   []byte
	pos int
}

func isWhite(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}
func isDelim(c byte) bool { return strings.IndexByte(delimiters, c) >= 0 }

func (l *lexer) skip() {
	for l.pos < len(l.b) {
		switch c := l.b[l.pos]; {
		case c == '%':
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
		case isWhite(c):
			l.pos++
		default:
			return
		}
	}
}

// keyword reads a regular token (number, keyword).
func (l *lexer) keyword() string {
	l.skip()
	s := l.pos
	for l.pos < len(l.b) && !isWhite(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
		l.pos++
	}
	return string(l.b[s:l.pos])
}

func (l *lexer) value() (any, error) {
	l.skip()
	if l.pos >= len(l.b) {
		return nil, io.ErrUnexpectedEOF
	}
	switch c := l.b[l.pos]; {
	case c == '/':
		l.pos++
		s := l.pos
		for l.pos < len(l.b) && !isWhite(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
			l.pos++
		}
		return rName(l.b[s:l.pos]), nil
	case c == '(':
		return l.literal()
	case c == '<' && l.pos+1 < len(l.b) && l.b[l.pos+1] == '<':
		l.pos += 2
		d := rDict{}
		for {
			l.skip()
			if bytes.HasPrefix(l.b[l.pos:], []byte(">>")) {
				l.pos += 2
				return d, nil
			}
			k, err := l.value()
			if err != nil {
				return nil, err
			}
			name, ok := k.(rName)
			if !ok {
				return nil, fmt.Errorf("dictionary key %v at %d is not a name", k, l.pos)
			}
			v, err := l.value()
			if err != nil {
				return nil, err
			}
			d[string(name)] = v
		}
	case c == '<':
		e := bytes.IndexByte(l.b[l.pos:], '>')
		if e < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		h := bytes.Map(func(r rune) rune {
			if isWhite(byte(r)) {
				return -1
			}
			return r
		}, l.b[l.pos+1:l.pos+e])
		l.pos += e + 1
		if len(h)%2 == 1 {
			h = append(h, '0')
		}
		out := make([]byte, len(h)/2)
		for i := range out {
			v, err := strconv.ParseUint(string(h[2*i:2*i+2]), 16, 8)
			if err != nil {
				return nil, err
			}
			out[i] = byte(v)
		}
		return rString(out), nil
	case c == '[':
		l.pos++
		var a []any
		for {
			l.skip()
			if l.pos < len(l.b) && l.b[l.pos] == ']' {
				l.pos++
				return a, nil
			}
			v, err := l.value()
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	}
	tok := l.keyword()
	switch tok {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	case "":
		return nil, fmt.Errorf("unexpected %q at %d", l.b[l.pos], l.pos)
	}
	n, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return nil, fmt.Errorf("bad token %q at %d", tok, l.pos)
	}
	// An integer followed by "G R" is a reference.
	if save := l.pos; n == float64(int(n)) {
		if g := l.keyword(); g != "" && g[0] >= '0' && g[0] <= '9' {
			if l.keyword() == "R" {
				return rRef(int(n)), nil
			}
		}
		l.pos = save
	}
	return n, nil
}

func (l *lexer) literal() (rString, error) {
	l.pos++ // (
	var out []byte
	depth := 0
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		switch c {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return out, nil
			}
			depth--
		case '\\':
			c = l.b[l.pos]
			l.pos++
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\n':
				continue
			default:
				if c >= '0' && c <= '7' {
					v := int(c - '0')
					for i := 0; i < 2 && l.b[l.pos] >= '0' && l.b[l.pos] <= '7'; i++ {
						v = v*8 + int(l.b[l.pos]-'0')
						l.pos++
					}
					c = byte(v)
				}
			}
		}
		out = append(out, c)
	}
	return nil, io.ErrUnexpectedEOF
}

// indirect parses "n 0 obj value [stream] endobj" at off.
func (r *reader) indirect(off int64) (id int, value any, err error) {
	l := &lexer{b: r.data, pos: int(off)}
	n, err := strconv.Atoi(l.keyword())
	if err != nil {
		return 0, nil, fmt.Errorf("no object at %d", off)
	}
	if g, kw := l.keyword(), l.keyword(); g != "0" || kw != "obj" {
		return 0, nil, fmt.Errorf("object %d: bad header", n)
	}
	v, err := l.value()
	if err != nil {
		return 0, nil, fmt.Errorf("object %d: %w", n, err)
	}
	l.skip()
	if bytes.HasPrefix(l.b[l.pos:], []byte("stream")) {
		l.pos += len("stream")
		if l.b[l.pos] == '\r' {
			l.pos++
		}
		if l.b[l.pos] != '\n' {
			return 0, nil, fmt.Errorf("object %d: bad stream keyword", n)
		}
		l.pos++
		d := v.(rDict)
		length, ok := d["Length"].(float64)
		if !ok {
			return 0, nil, fmt.Errorf("object %d: stream without direct /Length", n)
		}
		end := l.pos + int(length)
		if end > len(l.b) {
			return 0, nil, fmt.Errorf("object %d: /Length past end of file", n)
		}
		v = &rStream{dict: d, raw: l.b[l.pos:end]}
		l.pos = end
		l.skip()
		if l.keyword() != "endstream" {
			return 0, nil, fmt.Errorf("object %d: /Length does not lead to endstream", n)
		}
	}
	if l.keyword() != "endobj" {
		return 0, nil, fmt.Errorf("object %d: no endobj", n)
	}
	return n, v, nil
}

// ---- opening ----

var startxrefRe = regexp.MustCompile(`startxref\s+(\d+)\s+%%EOF\s*$`)

// openPDF parses the cross-reference data of a PDF and, when it is
// encrypted, authenticates with password.
func openPDF(data []byte, password string) (*reader, error) {
	r := &reader{data: data, xref: map[int][3]int64{}, cache: map[int]rObj{}}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, errors.New("no header")
	}
	m := startxrefRe.FindSubmatch(data)
	if m == nil {
		return nil, errors.New("no startxref")
	}
	off, _ := strconv.ParseInt(string(m[1]), 10, 64)
	if off <= 0 || off >= int64(len(data)) {
		return nil, errors.New("bad startxref")
	}
	if bytes.HasPrefix(data[off:], []byte("xref")) {
		if err := r.readXRefTable(off); err != nil {
			return nil, err
		}
	} else if err := r.readXRefStream(off); err != nil {
		return nil, err
	}
	if ref, ok := r.trailer["Encrypt"].(rRef); ok {
		r.encID = int(ref)
		e := r.xref[r.encID]
		if e[0] != 1 {
			return nil, errors.New("encryption dictionary is not a plain indirect object")
		}
		_, v, err := r.indirect(e[1])
		if err != nil {
			return nil, err
		}
		r.enc = v.(rDict)
		if err := r.authenticate(password); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *reader) readXRefTable(off int64) error {
	l := &lexer{b: r.data, pos: int(off)}
	l.keyword() // xref
	start, _ := strconv.Atoi(l.keyword())
	count, _ := strconv.Atoi(l.keyword())
	l.skip()
	for i := range count {
		e := string(r.data[l.pos : l.pos+20])
		l.pos += 20
		var o, g int64
		var t string
		if _, err := fmt.Sscanf(e, "%d %d %s", &o, &g, &t); err != nil {
			return fmt.Errorf("bad xref entry %q", e)
		}
		if t == "n" {
			r.xref[start+i] = [3]int64{1, o, g}
		}
	}
	if l.keyword() != "trailer" {
		return errors.New("no trailer")
	}
	v, err := l.value()
	if err != nil {
		return err
	}
	r.trailer = v.(rDict)
	if size := int(r.trailer["Size"].(float64)); size != start+count {
		return fmt.Errorf("/Size %d but %d xref entries", size, count)
	}
	return nil
}

func inflate(b []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

func (r *reader) readXRefStream(off int64) error {
	r.xrefStm = true
	n, v, err := r.indirect(off)
	if err != nil {
		return err
	}
	s, ok := v.(*rStream)
	if !ok || s.dict["Type"] != rName("XRef") {
		return fmt.Errorf("startxref points at object %d, not an xref stream", n)
	}
	r.trailer = s.dict
	data, err := inflate(s.raw) // never encrypted
	if err != nil {
		return err
	}
	var w [3]int
	for i, x := range s.dict["W"].([]any) {
		w[i] = int(x.(float64))
	}
	cols := w[0] + w[1] + w[2]
	if dp, ok := s.dict["DecodeParms"].(rDict); ok {
		if dp["Predictor"] != 12.0 || int(dp["Columns"].(float64)) != cols {
			return fmt.Errorf("unexpected predictor %v", dp)
		}
		prev := make([]byte, cols)
		var out []byte
		for i := 0; i < len(data); i += cols + 1 {
			if data[i] != 2 {
				return fmt.Errorf("unexpected PNG filter %d", data[i])
			}
			row := data[i+1 : i+1+cols]
			for c := range row {
				prev[c] += row[c]
			}
			out = append(out, prev...)
		}
		data = out
	}
	size := int(s.dict["Size"].(float64))
	index := []any{0.0, float64(size)}
	if ix, ok := s.dict["Index"].([]any); ok {
		index = ix
	}
	field := func(row []byte, i int) int64 {
		var v int64
		start := 0
		for j := range i {
			start += w[j]
		}
		for _, c := range row[start : start+w[i]] {
			v = v<<8 | int64(c)
		}
		return v
	}
	pos := 0
	for k := 0; k < len(index); k += 2 {
		first, count := int(index[k].(float64)), int(index[k+1].(float64))
		for i := range count {
			if pos+cols > len(data) {
				return errors.New("xref stream truncated")
			}
			row := data[pos : pos+cols]
			pos += cols
			if t := field(row, 0); t != 0 {
				r.xref[first+i] = [3]int64{t, field(row, 1), field(row, 2)}
			}
		}
	}
	if pos != len(data) {
		return fmt.Errorf("xref stream has %d extra bytes", len(data)-pos)
	}
	if e := r.xref[n]; e[0] != 1 || e[1] != off {
		return errors.New("xref stream does not list itself")
	}
	return nil
}

// ---- security handler ----

func aesCBCDecrypt(key, iv, data []byte) []byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return out
}

// authenticate tries password as the owner password, then as the user
// password, and sets the file key.
func (r *reader) authenticate(password string) error {
	e := r.enc
	if e["Filter"] != rName("Standard") {
		return errors.New("not the Standard security handler")
	}
	r.rev = int(e["R"].(float64))
	o, u := []byte(e["O"].(rString)), []byte(e["U"].(rString))
	p := uint32(int32(e["P"].(float64)))
	switch r.rev {
	case 6:
		cf := e["CF"].(rDict)["StdCF"].(rDict)
		if e["V"] != 5.0 || cf["CFM"] != rName("AESV3") || e["StmF"] != rName("StdCF") || e["StrF"] != rName("StdCF") {
			return fmt.Errorf("unexpected revision 6 dictionary %v", e)
		}
		if len(o) != 48 || len(u) != 48 {
			return errors.New("/O and /U must be 48 bytes")
		}
		pw := utf8Password(password)
		switch {
		case bytes.Equal(hash2B(pw, o[32:40], u), o[:32]):
			r.key = aesCBCDecrypt(hash2B(pw, o[40:48], u), make([]byte, 16), e["OE"].(rString))
			r.owner = true
		case bytes.Equal(hash2B(pw, u[32:40], nil), u[:32]):
			r.key = aesCBCDecrypt(hash2B(pw, u[40:48], nil), make([]byte, 16), e["UE"].(rString))
		default:
			return errBadPassword
		}
		// Validate /Perms: decrypted with the file key, it repeats /P.
		perms := make([]byte, 16)
		block, _ := aes.NewCipher(r.key)
		block.Decrypt(perms, e["Perms"].(rString))
		if string(perms[9:12]) != "adb" || binary.LittleEndian.Uint32(perms) != p ||
			binary.LittleEndian.Uint32(perms[4:]) != 0xFFFFFFFF || perms[8] != 'T' {
			return fmt.Errorf("/Perms does not match: % x", perms)
		}
		if e["EncryptMetadata"] != true {
			return errors.New("/EncryptMetadata is not true")
		}
	case 4:
		cf := e["CF"].(rDict)["StdCF"].(rDict)
		if e["V"] != 4.0 || cf["CFM"] != rName("AESV2") || e["Length"] != 128.0 {
			return fmt.Errorf("unexpected revision 4 dictionary %v", e)
		}
		id := []byte(r.trailer["ID"].([]any)[0].(rString))
		pw, err := pdfDocPassword(password)
		if err != nil {
			return err
		}
		userKey := func(user []byte) []byte {
			key := r4FileKey(user, o, p, id)
			// Algorithm 6: compare the first 16 bytes of /U.
			h := md5.Sum(append(append([]byte(nil), passwordPad...), id...))
			got := h[:]
			for i := range 20 {
				k := make([]byte, len(key))
				for j := range key {
					k[j] = key[j] ^ byte(i)
				}
				c, _ := rc4.NewCipher(k)
				c.XORKeyStream(got, got)
			}
			if !bytes.Equal(got, u[:16]) {
				return nil
			}
			return key
		}
		// Algorithm 7: recover the user password from /O.
		sum := md5.Sum(padPassword(pw))
		for range 50 {
			sum = md5.Sum(sum[:])
		}
		user := append([]byte(nil), o...)
		for i := 19; i >= 0; i-- {
			k := make([]byte, 16)
			for j := range k {
				k[j] = sum[j] ^ byte(i)
			}
			c, _ := rc4.NewCipher(k)
			c.XORKeyStream(user, user)
		}
		if key := userKey(user); key != nil {
			r.key, r.owner = key, true
		} else if key := userKey(pw); key != nil {
			r.key = key
		} else {
			return errBadPassword
		}
	default:
		return fmt.Errorf("unsupported revision %d", r.rev)
	}
	return nil
}

// permissions returns the /P value.
func (r *reader) permissions() uint32 { return uint32(int32(r.enc["P"].(float64))) }

// decrypt decrypts a string or stream of object n.
func (r *reader) decrypt(n int, b []byte) ([]byte, error) {
	if len(b) < 32 || len(b)%16 != 0 {
		return nil, fmt.Errorf("object %d: encrypted data of length %d", n, len(b))
	}
	key := r.key
	if r.rev == 4 {
		h := md5.New()
		h.Write(r.key)
		h.Write([]byte{byte(n), byte(n >> 8), byte(n >> 16), 0, 0})
		h.Write([]byte("sAlT"))
		key = h.Sum(nil)
	}
	out := aesCBCDecrypt(key, b[:16], b[16:])
	pad := int(out[len(out)-1])
	if pad < 1 || pad > 16 {
		return nil, fmt.Errorf("object %d: bad padding", n)
	}
	for _, c := range out[len(out)-pad:] {
		if int(c) != pad {
			return nil, fmt.Errorf("object %d: bad padding", n)
		}
	}
	return out[:len(out)-pad], nil
}

// decryptStrings replaces every string inside v by its decryption.
func (r *reader) decryptStrings(n int, v any) (any, error) {
	switch x := v.(type) {
	case rString:
		s, err := r.decrypt(n, x)
		return rString(s), err
	case []any:
		for i := range x {
			var err error
			if x[i], err = r.decryptStrings(n, x[i]); err != nil {
				return nil, err
			}
		}
	case rDict:
		for k := range x {
			var err error
			if x[k], err = r.decryptStrings(n, x[k]); err != nil {
				return nil, err
			}
		}
	case *rStream:
		_, err := r.decryptStrings(n, x.dict)
		return x, err
	}
	return v, nil
}

// ---- objects ----

// object returns object n with its strings decrypted.
func (r *reader) object(n int) (rObj, error) {
	if o, ok := r.cache[n]; ok {
		return o, nil
	}
	e, ok := r.xref[n]
	if !ok {
		return rObj{}, fmt.Errorf("object %d is not in the cross-reference", n)
	}
	var o rObj
	switch e[0] {
	case 1:
		got, v, err := r.indirect(e[1])
		if err != nil {
			return rObj{}, err
		}
		if got != n {
			return rObj{}, fmt.Errorf("xref entry %d points at object %d", n, got)
		}
		s, isStream := v.(*rStream)
		xrefStream := isStream && s.dict["Type"] == rName("XRef") // not encrypted
		if r.enc != nil && n != r.encID && !xrefStream {
			if v, err = r.decryptStrings(n, v); err != nil {
				return rObj{}, err
			}
		}
		o.val = v
	case 2:
		stmN := int(e[1])
		data, err := r.streamData(stmN)
		if err != nil {
			return rObj{}, err
		}
		so, _ := r.object(stmN)
		d := so.val.(*rStream).dict
		if d["Type"] != rName("ObjStm") {
			return rObj{}, fmt.Errorf("object %d: container %d is not an object stream", n, stmN)
		}
		count, first := int(d["N"].(float64)), int(d["First"].(float64))
		l := &lexer{b: data}
		for i := range count {
			num, _ := strconv.Atoi(l.keyword())
			off, _ := strconv.Atoi(l.keyword())
			if i == int(e[2]) {
				if num != n {
					return rObj{}, fmt.Errorf("object stream %d entry %d is object %d, want %d", stmN, i, num, n)
				}
				ol := &lexer{b: data, pos: first + off}
				v, err := ol.value()
				if err != nil {
					return rObj{}, fmt.Errorf("object %d in stream %d: %w", n, stmN, err)
				}
				o = rObj{val: v, inObjStm: true}
			}
		}
		if o.val == nil {
			return rObj{}, fmt.Errorf("object %d not found in stream %d", n, stmN)
		}
	default:
		return rObj{}, fmt.Errorf("object %d: xref type %d", n, e[0])
	}
	r.cache[n] = o
	return o, nil
}

// streamData returns the decrypted, decoded data of stream object n.
func (r *reader) streamData(n int) ([]byte, error) {
	o, err := r.object(n)
	if err != nil {
		return nil, err
	}
	s, ok := o.val.(*rStream)
	if !ok {
		return nil, fmt.Errorf("object %d is not a stream", n)
	}
	data := s.raw
	if r.enc != nil {
		if data, err = r.decrypt(n, data); err != nil {
			return nil, err
		}
	}
	switch s.dict["Filter"] {
	case nil:
	case rName("FlateDecode"):
		return inflate(data)
	default:
		if s.dict["Filter"] != rName("DCTDecode") {
			return nil, fmt.Errorf("object %d: filter %v", n, s.dict["Filter"])
		}
	}
	return data, nil
}

// resolve follows a reference.
func (r *reader) resolve(v any) any {
	if ref, ok := v.(rRef); ok {
		o, err := r.object(int(ref))
		if err != nil {
			panic(err)
		}
		return o.val
	}
	return v
}

func (r *reader) dict(v any) rDict {
	switch x := r.resolve(v).(type) {
	case rDict:
		return x
	case *rStream:
		return x.dict
	}
	return nil
}

// textOf decodes a text string (PDFDocEncoding as Latin-1, or UTF-16BE).
func textOf(v any) string {
	s, _ := v.(rString)
	if len(s) >= 2 && s[0] == 0xFE && s[1] == 0xFF {
		units := make([]uint16, 0, len(s)/2)
		for i := 2; i+1 < len(s); i += 2 {
			units = append(units, uint16(s[i])<<8|uint16(s[i+1]))
		}
		return string(utf16.Decode(units))
	}
	return string(s)
}

// numbers returns every object number in the cross-reference.
func (r *reader) numbers() []int {
	var ns []int
	for n := range len(r.xref) + 1 {
		if _, ok := r.xref[n]; ok {
			ns = append(ns, n)
		}
	}
	return ns
}
