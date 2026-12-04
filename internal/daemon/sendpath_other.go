//go:build !windows

package daemon

import "os"

func filePathHasGitComponent(*os.File) bool { return false }
func rootPathHasGitComponent(*os.Root) bool { return false }
