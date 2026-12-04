//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
	"time"
)

// reraise ends the process by sig, with its default action, so that the
// shell sees a command killed by Ctrl-C (and a script stops) as it does for
// wkhtmltopdf, which installs no handler.
func reraise(sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok {
		signal.Reset(s)
		_ = syscall.Kill(os.Getpid(), s) // if it fails, the exit below still reports the signal
		time.Sleep(time.Second)          // the signal is delivered asynchronously
		os.Exit(128 + int(s))
	}
	os.Exit(exitError)
}
