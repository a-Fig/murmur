//go:build !windows

package attrib

import "os"

func openShared(path string) (*os.File, error) { return os.Open(path) }
