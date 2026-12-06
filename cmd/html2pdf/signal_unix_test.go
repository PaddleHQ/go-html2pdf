//go:build unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHelperMain runs main with the arguments after "--" when the test
// binary is started by TestSignalKills.
func TestHelperMain(t *testing.T) {
	if os.Getenv("HTML2PDF_HELPER_MAIN") != "1" {
		t.Skip("run by TestSignalKills")
	}
	for i, a := range os.Args {
		if a == "--" {
			os.Args = append([]string{"html2pdf"}, os.Args[i+1:]...)
			break
		}
	}
	main()
}

// Ctrl-C stops a command waiting on stdin, and the command dies by the
// signal, as wkhtmltopdf does, so that a shell loop stops too.
func TestSignalKills(t *testing.T) {
	for _, args := range [][]string{{"-q", "-", "out.pdf"}, {"-q", "--read-args-from-stdin"}} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestHelperMain$", "--"}, args...)...) //nolint:gosec // G204: the test binary itself
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HTML2PDF_HELPER_MAIN=1")
		stdin, err := cmd.StdinPipe() // held open: the command waits on it
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		time.Sleep(500 * time.Millisecond)
		require.NoError(t, cmd.Process.Signal(os.Interrupt))
		var waitErr error
		done := make(chan struct{})
		go func() { waitErr = cmd.Wait(); close(done) }()
		select {
		case <-done:
			var exitErr *exec.ExitError
			if waitErr != nil && !errors.As(waitErr, &exitErr) {
				t.Errorf("%v: wait: %v", args, waitErr)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Errorf("%v: still running after SIGINT", args)
		}
		ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
		require.True(t, ok)
		assert.True(t, ws.Signaled() && ws.Signal() == syscall.SIGINT, "%v: want killed by SIGINT, got %v", args, cmd.ProcessState)
		_ = stdin.Close() // Wait closed it already
	}
}
