package gitx

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestClearRepoEnvTakesOutRepositoryVariablesAndKeepsSettings(t *testing.T) {
	gone := []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_QUARANTINE_PATH", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG"}
	kept := []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
		"GIT_SSH", "GIT_SSH_COMMAND", "GIT_ASKPASS", "GIT_AUTHOR_NAME", "HTTPS_PROXY", "GIT_SSL_CAINFO"}
	for _, name := range append(append([]string{}, gone...), kept...) {
		t.Setenv(name, "x")
	}
	ClearRepoEnv()
	for _, name := range gone {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still set (%q)", name, v)
		}
	}
	for _, name := range kept {
		if os.Getenv(name) != "x" {
			t.Errorf("%s was taken out", name)
		}
	}
}

// Windows names are the same whatever their case, and so are git's there.
func TestClearRepoEnvMatchesWindowsNamesWithoutCase(t *testing.T) {
	if !isRepoEnv("Git_Dir", true) || isRepoEnv("Git_Dir", false) || isRepoEnv("GIT_CONFIG_COUNT", true) {
		t.Error("isRepoEnv folds case only where asked, and never matches a setting")
	}
	if runtime.GOOS != "windows" {
		return
	}
	t.Setenv("Git_Index_File", "x")
	ClearRepoEnv()
	for _, kv := range os.Environ() {
		if strings.EqualFold(strings.SplitN(kv, "=", 2)[0], "GIT_INDEX_FILE") {
			t.Errorf("still set: %s", kv)
		}
	}
}
