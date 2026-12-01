package gitx

import (
	"os"
	"runtime"
	"strings"
)

// repoEnv is the variables that point git at one repository, one index or one object store. Git
// sets them for the hooks it runs and for `rebase --exec` and `bisect run`, and takes them out
// itself before it runs a command in another repository. It is
// `git rev-parse --local-env-vars` (git 2.53), less GIT_CONFIG_COUNT, plus two that list lacks:
// GIT_NAMESPACE, which changes which refs a command reads and writes, and GIT_QUARANTINE_PATH, which
// git sets for pre-receive hooks and which makes git refuse every ref update, a fetch's included.
//
// What isn't here is on purpose. GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n are
// settings a person sets for every git they run (a credential helper, say), and the first is on
// git's list only because git treats it as per-repository. GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM,
// GIT_SSH, GIT_SSH_COMMAND, GIT_ASKPASS, the proxy and TLS settings and the author and committer
// names are about who the user is and how they sign in, not which repository.
// GIT_CEILING_DIRECTORIES and GIT_DISCOVERY_ACROSS_FILESYSTEM only limit how far up a search goes.
var repoEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_CONFIG",
	"GIT_CONFIG_PARAMETERS", // how `git -c` hands one command's options to the git it runs
	"GIT_DIR",
	"GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_NAMESPACE",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_QUARANTINE_PATH",
	"GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE",
	"GIT_WORK_TREE",
}

// ClearRepoEnv takes git's repository variables out of this process's environment, so that
// neither it nor anything it runs has them. It is for a daemon, which outlives the command that
// started it: kept, a hook's GIT_DIR would make every git it runs without --git-dir answer for
// that one repository, whichever folder it ran in. A command a person runs has no business
// calling it: it is right to follow them, as git does.
func ClearRepoEnv() {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if isRepoEnv(name, runtime.GOOS == "windows") {
			os.Unsetenv(name)
		}
	}
}

// isRepoEnv says whether name is one of repoEnv. Windows matches names without regard to case, and
// git there does the same; elsewhere git_dir is a different variable.
func isRepoEnv(name string, foldCase bool) bool {
	if foldCase {
		name = strings.ToUpper(name)
	}
	for _, v := range repoEnv {
		if name == v {
			return true
		}
	}
	return false
}
