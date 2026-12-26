//go:build !windows

package wikicli

import (
	"os"
	"testing"
)

func assertPrivateConfig(t *testing.T, configPath string) {
	t.Helper()
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode=%o want=600", info.Mode().Perm())
	}
}
