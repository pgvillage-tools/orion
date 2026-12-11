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
	"os"
	"path/filepath"
	"syscall"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("MkdirPrivate", func() {
	var tmpDir string
	BeforeEach(func() {
		// a known umask, so the modes are predictable
		DeferCleanup(syscall.Umask, syscall.Umask(0o022))
		tmpDir = GinkgoT().TempDir()
	})
	perm := func(path string) os.FileMode {
		info, err := os.Stat(path)
		Ω(err).NotTo(HaveOccurred())
		return info.Mode().Perm()
	}

	It("creates the dir for the owner only, and its missing parents like mkdir -p", func() {
		dir := filepath.Join(tmpDir, "var", "lib", "orion", "api")
		Ω(MkdirPrivate(dir)).To(Succeed())
		Ω(perm(dir)).To(Equal(privateDirMode))
		for _, parent := range []string{"var", "var/lib", "var/lib/orion"} {
			Ω(perm(filepath.Join(tmpDir, parent))).To(Equal(publicDirMode), parent)
		}
	})
	It("leaves an existing dir as it is", func() {
		dir := filepath.Join(tmpDir, "existing")
		Ω(os.Mkdir(dir, 0o750)).To(Succeed())
		Ω(MkdirPrivate(dir)).To(Succeed())
		Ω(perm(dir)).To(Equal(os.FileMode(0o750)))
	})
	It("refuses a file", func() {
		path := filepath.Join(tmpDir, "file")
		Ω(os.WriteFile(path, nil, 0o600)).To(Succeed())
		Ω(MkdirPrivate(path)).To(MatchError(ContainSubstring("not a directory")))
	})
	It("is used by WriteFile for a missing directory", func() {
		path := filepath.Join(tmpDir, "a", "b", "tls.key")
		Ω(WriteFile(path, []byte("key"), true)).To(Succeed())
		Ω(perm(filepath.Join(tmpDir, "a", "b"))).To(Equal(privateDirMode))
		Ω(perm(filepath.Join(tmpDir, "a"))).To(Equal(publicDirMode))
		Ω(perm(path)).To(Equal(privateFileMode))
	})
})
