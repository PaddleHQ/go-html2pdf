//go:build !unix

package main

import "os"

// reraise ends the process after a signal: Windows has no signal to raise,
// so it exits with the status a shell gives a command killed by SIGINT.
func reraise(os.Signal) { os.Exit(130) }
