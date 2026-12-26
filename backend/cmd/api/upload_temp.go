package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

const (
	uploadTempPrefix   = "anby-upload-"
	uploadTempLockName = ".owner"
	uploadInitLockName = ".anby-upload-init.lock"
)

// Each process holds its directory lock for its entire lifetime. A shared
// upload volume can therefore reclaim crashed processes without age guesses
// or deleting another API's active multipart files.
func prepareUploadTemp(parent string) (string, func(), error) {
	initLock := flock.New(filepath.Join(parent, uploadInitLockName), flock.SetPermissions(0600))
	if err := initLock.Lock(); err != nil {
		return "", nil, err
	}
	defer initLock.Close()
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), uploadTempPrefix) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		owner := flock.New(filepath.Join(path, uploadTempLockName), flock.SetPermissions(0600))
		locked, err := owner.TryLock()
		if err != nil {
			return "", nil, err
		}
		if !locked {
			continue
		}
		// The init lock serializes creation and deletion. Close the file before
		// removing its parent, as required by filesystems with open-handle checks.
		if err := owner.Close(); err != nil {
			return "", nil, err
		}
		if err := os.RemoveAll(path); err != nil {
			return "", nil, err
		}
	}
	path, err := os.MkdirTemp(parent, uploadTempPrefix)
	if err != nil {
		return "", nil, err
	}
	owner := flock.New(filepath.Join(path, uploadTempLockName), flock.SetPermissions(0600))
	if err := owner.Lock(); err != nil {
		_ = os.RemoveAll(path)
		return "", nil, err
	}
	cleanup := func() {
		if err := initLock.Lock(); err != nil {
			_ = owner.Close()
			return
		}
		defer initLock.Close()
		_ = owner.Close()
		_ = os.RemoveAll(path)
	}
	return path, cleanup, nil
}
