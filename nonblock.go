//go:build !js && !wasip1

package html2pdf

import "syscall"

// oNonblock opens a local file without blocking on a FIFO or a device.
const oNonblock = syscall.O_NONBLOCK
