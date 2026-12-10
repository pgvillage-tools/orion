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
	"os"
	"path/filepath"

	"github.com/Masterminds/semver/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("BinDirFinder", func() {
	var (
		root    string
		dataDir string
		finder  BinDirFinder
	)
	// install creates a bin dir with all binaries (or only some of them) below root
	install := func(dir string, only ...string) string {
		dir = filepath.Join(root, dir)
		Ω(os.MkdirAll(dir, 0o755)).To(Succeed())
		names := binaries
		if len(only) > 0 {
			names = only
		}
		for _, b := range names {
			Ω(os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/false\n"), 0o755)).To(Succeed())
		}
		return dir
	}
	writePGVersion := func(v string) {
		Ω(os.MkdirAll(dataDir, 0o700)).To(Succeed())
		Ω(os.WriteFile(filepath.Join(dataDir, "PG_VERSION"), []byte(v+"\n"), 0o600)).To(Succeed())
	}

	BeforeEach(func() {
		root = GinkgoT().TempDir()
		dataDir = filepath.Join(root, "data", "postgres")
		finder = BinDirFinder{
			LookPath: func(string) (string, error) { return "", errors.New("not in PATH") },
			Globs: []string{
				filepath.Join(root, "usr/lib/postgresql/*/bin"),
				filepath.Join(root, "usr/pgsql-*/bin"),
				filepath.Join(root, "usr/local/pgsql/bin"),
			},
			BinaryVersion: func(string) (*semver.Version, error) { return semver.NewVersion("17.2") },
		}
	})

	It("doesn't use PATH with only some binaries in it", func() {
		want := install("usr/lib/postgresql/18/bin")
		// like Debian: pg_basebackup in /usr/bin, pg_ctl and initdb not
		finder.LookPath = func(file string) (string, error) {
			if file == "pg_basebackup" {
				return "/usr/bin/pg_basebackup", nil
			}
			return "", errors.New("not in PATH")
		}
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("keeps using PATH when all binaries are in it", func() {
		install("usr/lib/postgresql/18/bin")
		finder.LookPath = func(string) (string, error) { return "/opt/pg/bin/pg_ctl", nil }
		dir, reason, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(BeEmpty())
		Ω(reason).To(ContainSubstring("/opt/pg/bin/pg_ctl"))
	})
	It("takes the highest version for a new data directory", func() {
		install("usr/lib/postgresql/9.6/bin")
		install("usr/lib/postgresql/18/bin")
		want := install("usr/lib/postgresql/19/bin")
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("finds the RHEL layout", func() {
		want := install("usr/pgsql-18/bin")
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("asks the binaries their version without a version in the path", func() {
		want := install("usr/local/pgsql/bin")
		writePGVersion("17")
		dir, reason, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
		Ω(reason).To(ContainSubstring("version 17"))
	})
	It("takes the version of an existing data directory, not the highest", func() {
		want := install("usr/lib/postgresql/18/bin")
		install("usr/lib/postgresql/19/bin")
		writePGVersion("18")
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("matches a version before 10 on major and minor", func() {
		install("usr/lib/postgresql/9.5/bin")
		want := install("usr/lib/postgresql/9.6/bin")
		writePGVersion("9.6")
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("refuses binaries of another version than the data directory", func() {
		install("usr/lib/postgresql/19/bin")
		writePGVersion("18")
		_, _, err := finder.Find(dataDir)
		Ω(err).To(MatchError(And(ContainSubstring("PostgreSQL 18"), ContainSubstring("19"))))
	})
	It("skips a directory without all binaries", func() {
		install("usr/lib/postgresql/19/bin", "pg_ctl", "postgres")
		want := install("usr/lib/postgresql/18/bin")
		dir, _, err := finder.Find(dataDir)
		Ω(err).NotTo(HaveOccurred())
		Ω(dir).To(Equal(want))
	})
	It("fails without any binaries", func() {
		_, _, err := finder.Find(dataDir)
		Ω(err).To(MatchError(ContainSubstring("--pg-bin-path")))
	})
})
