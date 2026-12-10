// Copyright 2026 PgVillage
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied
// See the License for the specific language governing permissions and
// limitations under the License.

package tls

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	privateDirMode  os.FileMode = 0o700
	publicDirMode   os.FileMode = 0o755
	privateFileMode os.FileMode = 0o600
	publicFileMode  os.FileMode = 0o644
)

// MkdirPrivate creates dir, only accessible by the owner, when it doesn't exist. Its missing parents are created like
// mkdir -p does (0755, minus the umask), so other users can still reach directories next to it: e.g. a keeper running
// as postgres with its data directory next to the pki directory of an api running as root. An existing dir is left
// as it is.
func MkdirPrivate(dir string) error {
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), publicDirMode); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", filepath.Dir(dir), err)
	}
	if err := os.Mkdir(dir, privateDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}
	return nil
}

// writeFile writes data to a temporary file next to path, and renames it to path. The directory is created with
// MkdirPrivate when it doesn't exist.
func writeFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := MkdirPrivate(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		// Only fails when the rename succeeded
		_ = os.Remove(tmp.Name())
	}()
	if err = tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// WriteFile writes data to path (atomically, with a temporary file). Use private for private keys: they are only
// readable by the owner.
func WriteFile(path string, data []byte, private bool) error {
	mode := publicFileMode
	if private {
		mode = privateFileMode
	}
	return writeFile(path, data, mode)
}
