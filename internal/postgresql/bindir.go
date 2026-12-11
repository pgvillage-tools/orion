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

package postgresql

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// BinDirGlobs are the directories where PostgreSQL packages install their binaries, in order of preference. A * stands
// for the major version.
var BinDirGlobs = []string{
	"/usr/lib/postgresql/*/bin", // Debian and Ubuntu
	"/usr/pgsql-*/bin",          // RHEL and derivatives, with the PGDG repository
	"/usr/local/pgsql/bin",      // built from source
}

const (
	// firstSingleMajor is the first PostgreSQL version with a major version of one part (10, not 9.6)
	firstSingleMajor = 10
	// executable are the execute bits of a file mode
	executable = 0o111
)

// binaries are the PostgreSQL binaries the keeper runs
var binaries = []string{"pg_ctl", "initdb", "postgres", "pg_basebackup", "pg_rewind"}

// BinDirFinder finds the directory with the PostgreSQL binaries
type BinDirFinder struct {
	// LookPath finds a binary in PATH (exec.LookPath)
	LookPath func(file string) (string, error)
	// Globs are the directories to look in (BinDirGlobs)
	Globs []string
	// BinaryVersion returns the version of the binaries in a directory without a version in its path
	BinaryVersion func(binDir string) (*semver.Version, error)
}

// binDir is a directory with the PostgreSQL binaries, and their version
type binDir struct {
	path    string
	version *semver.Version
}

// FindBinDir finds the directory with the PostgreSQL binaries for the data directory dataDir: PATH, or else
// BinDirGlobs. See BinDirFinder.Find.
func FindBinDir(dataDir string) (dir string, reason string, err error) {
	return BinDirFinder{LookPath: exec.LookPath, Globs: BinDirGlobs, BinaryVersion: binaryVersion}.Find(dataDir)
}

// Find returns the directory with the PostgreSQL binaries for the data directory dataDir, and why it picked it:
//   - with all binaries in PATH, an empty dir: the binaries are run from PATH, like before;
//   - else the directory in Globs that has all binaries the keeper runs. With more than one, the version in PG_VERSION
//     of an existing data directory, or else the highest version. It never returns binaries of another version than
//     the one of an existing data directory.
func (f BinDirFinder) Find(dataDir string) (string, string, error) {
	if path, ok := f.inPath(); ok {
		return "", fmt.Sprintf("using the PostgreSQL binaries in PATH (%s)", path), nil
	}
	dirs, err := f.candidates()
	if err != nil {
		return "", "", err
	}
	if len(dirs) == 0 {
		return "", "", fmt.Errorf("no PostgreSQL binaries in PATH, nor in %s: set --pg-bin-path",
			strings.Join(f.Globs, ", "))
	}

	dataVersion, err := pgDataVersion(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		highest := slices.MaxFunc(dirs, func(a, b binDir) int { return a.version.Compare(b.version) })
		return highest.path, fmt.Sprintf("using the highest PostgreSQL version found (%s) for a new data directory",
			highest.version.Original()), nil
	}
	if err != nil {
		return "", "", err
	}
	for _, d := range dirs {
		if sameMajor(d.version, dataVersion) {
			return d.path, fmt.Sprintf("using the PostgreSQL binaries of version %s, the version of the data directory",
				dataVersion.Original()), nil
		}
	}
	found := make([]string, 0, len(dirs))
	for _, d := range dirs {
		found = append(found, fmt.Sprintf("%s (%s)", d.path, d.version.Original()))
	}
	return "", "", fmt.Errorf("the data directory %s is PostgreSQL %s, but only found %s: install PostgreSQL %s, "+
		"or set --pg-bin-path", dataDir, dataVersion.Original(), strings.Join(found, ", "), dataVersion.Original())
}

// inPath returns the path of pg_ctl when all binaries are in PATH. Only some of them isn't enough: e.g. Debian has
// pg_basebackup in /usr/bin (a wrapper of postgresql-client-common), but not pg_ctl or initdb.
func (f BinDirFinder) inPath() (string, bool) {
	var pgCtl string
	for _, b := range binaries {
		path, err := f.LookPath(b)
		if err != nil {
			return "", false
		}
		if b == "pg_ctl" {
			pgCtl = path
		}
	}
	return pgCtl, true
}

// candidates returns the directories in Globs with all binaries, with their version
func (f BinDirFinder) candidates() ([]binDir, error) {
	var dirs []binDir
	for _, glob := range f.Globs {
		matches, err := filepath.Glob(glob)
		if err != nil {
			return nil, fmt.Errorf("invalid glob %s: %w", glob, err)
		}
		slices.Sort(matches)
		for _, match := range matches {
			if !hasBinaries(match) {
				continue
			}
			version, err := f.version(glob, match)
			if err != nil {
				return nil, fmt.Errorf("cannot get the version of the PostgreSQL binaries in %s: %w", match, err)
			}
			dirs = append(dirs, binDir{path: match, version: version})
		}
	}
	return dirs, nil
}

// version returns the version of the binaries in match: the part of match for the * in glob, or else the version
// the binaries report
func (f BinDirFinder) version(glob, match string) (*semver.Version, error) {
	prefix, suffix, ok := strings.Cut(glob, "*")
	if !ok {
		return f.BinaryVersion(match)
	}
	return semver.NewVersion(strings.TrimSuffix(strings.TrimPrefix(match, prefix), suffix))
}

// sameMajor returns true when a and b are the same major version of PostgreSQL: e.g. 16 and 16.4, or 9.6 and 9.6.24
// (before 10, the major version had two parts)
func sameMajor(a, b *semver.Version) bool {
	if a.Major() != b.Major() {
		return false
	}
	return a.Major() >= firstSingleMajor || a.Minor() == b.Minor()
}

// hasBinaries returns true when dir has all binaries the keeper runs
func hasBinaries(dir string) bool {
	for _, b := range binaries {
		info, err := os.Stat(filepath.Join(dir, b))
		if err != nil || info.IsDir() || info.Mode().Perm()&executable == 0 {
			return false
		}
	}
	return true
}
