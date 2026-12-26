//go:build !windows

package wikicli

import "os"

func createPrivateTemp(directory string) (*os.File, error) {
	return os.CreateTemp(directory, ".cli-config-*")
}
