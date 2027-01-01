// Copyright 2027 PgVillage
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

package cmd

import (
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pgvillage-tools/orion/internal/pki"
)

var _ = Describe("pki issue", func() {
	var out string

	BeforeEach(func() {
		usePKIDir(GinkgoT().TempDir())
		_, _, err := run("pki", "init", "--api-dir", filepath.Join(GinkgoT().TempDir(), "api"))
		Ω(err).NotTo(HaveOccurred())
		out = GinkgoT().TempDir()
	})

	It("issues the server certificate of an etcd member", func() {
		stdoutText, _, err := run("pki", "issue", "etcd-server", "etcd1", "--san", "10.0.0.11",
			"--out", filepath.Join(out, "etcd1"))
		Ω(err).NotTo(HaveOccurred())
		Ω(stdoutText).To(And(ContainSubstring("Created the intermediate "+pki.EtcdClientIntermediate),
			ContainSubstring("Issued the etcd-server certificate etcd1 for [etcd1 localhost 10.0.0.11 127.0.0.1 ::1]")))
		for _, f := range []string{pki.EtcdServerCertFile, pki.EtcdServerKeyFile, pki.EtcdClientCAFile,
			pki.EtcdRootFile} {
			Ω(filepath.Join(out, "etcd1", f)).To(BeAnExistingFile())
		}
	})

	It("issues a client certificate for etcd, and lists it", func() {
		_, _, err := run("pki", "issue", "etcd-client", "orion-keeper", "--out", out)
		Ω(err).NotTo(HaveOccurred())
		for _, f := range []string{pki.EtcdClientCertFile, pki.EtcdClientKeyFile, pki.EtcdRootFile} {
			Ω(filepath.Join(out, f)).To(BeAnExistingFile())
		}
		listed, _, err := run("pki", "list", "--local")
		Ω(err).NotTo(HaveOccurred())
		Ω(listed).To(And(ContainSubstring(filepath.Join(pki.IssuedDir, pki.EtcdClient, "orion-keeper.crt")),
			ContainSubstring(filepath.Join(pki.CLICADir, pki.EtcdClientIntermediate, "ca.crt"))))
	})

	It("doesn't overwrite files without --force", func() {
		_, _, err := run("pki", "issue", "etcd-client", "orion-keeper", "--out", out)
		Ω(err).NotTo(HaveOccurred())
		_, _, err = run("pki", "issue", "etcd-client", "orion-keeper", "--out", out)
		Ω(err).To(MatchError(ContainSubstring("--force")))
		_, _, err = run("pki", "issue", "etcd-client", "orion-keeper", "--out", out, "--force")
		Ω(err).NotTo(HaveOccurred())
	})
})
