//go:build !unix

package font

import "io"

// mapRange is not available here: tables are read instead.
func mapRange(io.ReaderAt, int64, int64) ([]byte, func(), bool) { return nil, nil, false }
