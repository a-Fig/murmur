//go:build !windows

package daemon

import "os"

func longPathName(path string) string       { return path }
func filePathHasGitComponent(*os.File) bool { return false }
