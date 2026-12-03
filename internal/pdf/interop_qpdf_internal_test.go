package pdf

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireInteropEnv makes a missing qpdf a failure rather than a skip, for
// the CI job that installs it.
const requireInteropEnv = "HTML2PDF_REQUIRE_INTEROP"

func qpdfTool(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("qpdf")
	if err != nil {
		require.NotEqual(t, "1", os.Getenv(requireInteropEnv), "qpdf is not installed but %s=1", requireInteropEnv)
		t.Skip("qpdf not installed")
	}
	return path
}

func runQpdf(t *testing.T, qpdf string, args ...string) (string, error) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), qpdf, args...).CombinedOutput()
	return string(out), err
}

// TestQpdfInterop checks the output against qpdf, an independent reader of
// the Standard security handler that runs on every platform CI uses.
func TestQpdfInterop(t *testing.T) {
	qpdf := qpdfTool(t)
	perms := PermPrint | PermCopy
	for _, c := range []struct {
		name    string
		enc     *Encryption
		rev     string
		compact bool
	}{
		{"plain", nil, "", false},
		{"plain-compact", nil, "", true},
		{"aes128", &Encryption{UserPassword: "user", OwnerPassword: "owner", Permissions: perms, AES128: true}, "R = 4", false},
		{"aes128-compact", &Encryption{UserPassword: "user", OwnerPassword: "owner", Permissions: perms, AES128: true}, "R = 4", true},
		{"aes256", &Encryption{UserPassword: "user", OwnerPassword: "owner", Permissions: perms}, "R = 6", false},
		{"aes256-compact", &Encryption{UserPassword: "user", OwnerPassword: "owner", Permissions: perms}, "R = 6", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := secureDoc(t)
			require.NoError(t, d.SetEncryption(c.enc))
			d.SetObjectStreams(c.compact)
			path := filepath.Join(t.TempDir(), "doc.pdf")
			require.NoError(t, os.WriteFile(path, render(t, d), 0o644))

			if c.enc == nil {
				out, err := runQpdf(t, qpdf, "--check", path)
				require.NoError(t, err, "qpdf --check:\n%s", out)
				return
			}
			out, err := runQpdf(t, qpdf, "--password=wrong", "--check", path)
			assert.Error(t, err, "qpdf accepted a wrong password:\n%s", out)

			out, err = runQpdf(t, qpdf, "--password=user", "--check", path)
			require.NoError(t, err, "qpdf --check:\n%s", out)
			out, err = runQpdf(t, qpdf, "--password=user", "--show-encryption", path)
			require.NoError(t, err, "qpdf --show-encryption:\n%s", out)
			assert.Contains(t, out, c.rev, "qpdf encryption revision")
			assert.Contains(t, out, fmt.Sprintf("P = %d", int32(permissionValue(perms))), "qpdf permission bits")
			assert.Contains(t, out, "Supplied password is user password")

			decrypted := filepath.Join(t.TempDir(), "decrypted.pdf")
			out, err = runQpdf(t, qpdf, "--password=owner", "--decrypt", "--stream-data=uncompress", "--object-streams=disable", path, decrypted)
			require.NoError(t, err, "qpdf --decrypt:\n%s", out)
			plain, err := os.ReadFile(decrypted)
			require.NoError(t, err)
			for _, want := range []string{secretText, secretURI, "Ann Author"} {
				assert.Contains(t, string(plain), want, "decrypted file")
			}
		})
	}
}
