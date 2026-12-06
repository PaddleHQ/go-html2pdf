package pdf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pdfKitUnlockScript opens argv[0] once per password in argv[1:] and
// reports, for each, the lock state, PDFKit's permission flags and, when
// unlocked, the title, text, annotations and first outline entry.
const pdfKitUnlockScript = `ObjC.import('PDFKit');
function run(argv) {
  var out = "";
  for (var i = 1; i < argv.length; i++) {
    var doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
    if (doc.isNil()) return "FAILED TO OPEN";
    out += "[" + argv[i] + "] encrypted=" + doc.isEncrypted + " locked=" + doc.isLocked;
    var ok = doc.unlockWithPassword(argv[i]);
    out += " unlocked=" + ok + " status=" + doc.permissionsStatus +
      " print=" + doc.allowsPrinting + " copy=" + doc.allowsCopying + " changes=" + doc.allowsDocumentChanges +
      " assembly=" + doc.allowsDocumentAssembly + " accessibility=" + doc.allowsContentAccessibility +
      " commenting=" + doc.allowsCommenting + " forms=" + doc.allowsFormFieldEntry + "\n";
    if (ok) {
      out += "title=" + ObjC.unwrap(doc.documentAttributes.objectForKey("Title")) + "\n";
      out += "text=" + ObjC.unwrap(doc.pageAtIndex(0).string) + "\n";
      var an = doc.pageAtIndex(0).annotations;
      for (var j = 0; j < an.count; j++) {
        var a = an.objectAtIndex(j);
        if (!a.URL.isNil()) out += "uri=" + ObjC.unwrap(a.URL.absoluteString) + "\n";
        if (ObjC.unwrap(a.fieldName) == "name") out += "field=" + ObjC.unwrap(a.widgetStringValue) + "\n";
      }
      if (!doc.outlineRoot.isNil()) out += "outline=" + ObjC.unwrap(doc.outlineRoot.childAtIndex(0).label) + "\n";
    }
  }
  return out;
}`

// runPDFKit runs a PDFKit JavaScript script (a function run) on data and
// returns its output. It skips only when osascript cannot run; a script that
// throws, returns nothing or cannot open the document fails the test.
func runPDFKit(t *testing.T, script string, data []byte, args ...string) string {
	t.Helper()
	osascript, err := exec.LookPath("osascript")
	if err != nil {
		t.Skip("osascript not available")
	}
	path := filepath.Join(t.TempDir(), "doc.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o644))
	script += "\nvar scriptRun = run;\nrun = function (argv) { try { return scriptRun(argv); } catch (e) { return \"SCRIPT ERROR: \" + e; } };\n"
	raw, err := exec.CommandContext(t.Context(), osascript, append([]string{"-l", "JavaScript", "-e", script, path}, args...)...).Output()
	out := string(raw)
	if err != nil {
		t.Skipf("PDFKit scripting unavailable: %v\n%s", err, out)
	}
	require.NotEmpty(t, out, "PDFKit script returned nothing")
	require.NotContains(t, out, "FAILED TO OPEN", "PDFKit could not open the document")
	require.False(t, strings.HasPrefix(out, "SCRIPT ERROR"), "PDFKit script failed: %s", out)
	return out
}

// TestPDFKitEncryption checks with Apple's PDFKit, an independent
// implementation of the Standard security handler, that encrypted documents
// are locked, unlock with the user and the owner password but not a wrong
// one, report the granted permissions and decrypt to the expected text,
// metadata, annotations and outline. The passwords are ASCII: PDFKit does
// not accept non-ASCII revision 6 passwords (see the README).
func TestPDFKitEncryption(t *testing.T) {
	for _, c := range []struct {
		name string
		enc  Encryption
		// PDFKit flags expected with the user password. PDFKit derives
		// them coarsely: allowsDocumentChanges is set by any of modify,
		// assemble, annotate and fill forms, and allowsDocumentAssembly by
		// modify or assemble.
		user string
	}{
		{
			"aes256",
			Encryption{UserPassword: "user password", OwnerPassword: "owner", Permissions: PermPrint | PermAccessibility},
			"print=true copy=false changes=false assembly=false accessibility=true commenting=false forms=false",
		},
		{
			"aes128",
			Encryption{UserPassword: "user", OwnerPassword: "owner", Permissions: PermPrint | PermCopy | PermModify, AES128: true},
			"print=true copy=true changes=true assembly=true accessibility=false commenting=false forms=false",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := secureDoc(t)
			require.NoError(t, d.SetEncryption(&c.enc))
			out := runPDFKit(t, pdfKitUnlockScript, render(t, d), "wrong", c.enc.UserPassword, c.enc.OwnerPassword)
			sections := strings.Split(out, "[")
			require.Len(t, sections, 4, "unexpected output:\n%s", out)
			wrong, user, owner := sections[1], sections[2], sections[3]
			assert.True(t, strings.HasPrefix(wrong, "wrong] encrypted=true locked=true unlocked=false status=0"), "wrong password: %s", wrong)
			all := "print=true copy=true changes=true assembly=true accessibility=true commenting=true forms=true"
			for _, s := range []struct{ out, status, flags string }{{user, "1", c.user}, {owner, "2", all}} {
				assert.Contains(t, s.out, "] encrypted=true locked=true unlocked=true status="+s.status+" "+s.flags+"\n", "want status %s, %s", s.status, s.flags)
				wants := []string{
					"title=" + secretTitle + "\n", "text=" + secretText, "uri=" + secretURI + "\n",
					"field=" + secretValue + "\n", "outline=Chapter «one»\n",
				}
				if sansFace(400, false) != nil {
					wants = append(wants, "Embedded Wörld")
				}
				for _, w := range wants {
					assert.Contains(t, s.out, w, "PDFKit output")
				}
			}
		})
	}
}
