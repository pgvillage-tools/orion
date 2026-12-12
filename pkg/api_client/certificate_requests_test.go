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

package api_client_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

var _ = Describe("certificate requests", func() {
	It("GetCertificateRequests lists them", func() {
		c, requests := record(respond(http.StatusOK, "", `[{"uid":"k1","request":"cmVx"}]`))
		list, code, err := c.GetCertificateRequests()
		Ω(err).NotTo(HaveOccurred())
		Ω(code).To(Equal(http.StatusOK))
		Ω(list).To(HaveLen(1))
		Ω(list[0].UID).To(Equal("k1"))
		Ω(list[0].Request).To(Equal([]byte("req")))
		Ω((*requests)[0].method).To(Equal(http.MethodGet))
		Ω((*requests)[0].path).To(HaveSuffix("/pki/certificates"))
	})
	It("PutSignedCertificate puts the certificate of a keeper", func() {
		c, requests := record(respond(http.StatusOK, "", `{"uid":"k1","chain":"Y2hhaW4="}`))
		req, code, err := c.PutSignedCertificate("k1", endpoints.SignedCertificate{Chain: []byte("chain")})
		Ω(err).NotTo(HaveOccurred())
		Ω(code).To(Equal(http.StatusOK))
		Ω(req.Chain).To(Equal([]byte("chain")))
		Ω((*requests)[0].method).To(Equal(http.MethodPut))
		Ω((*requests)[0].path).To(HaveSuffix("/pki/certificates/k1"))
		Ω((*requests)[0].body).To(ContainSubstring(`"chain":"Y2hhaW4="`))
	})
	It("PutSignedCertificate returns the error of the api", func() {
		c, _ := record(func(w http.ResponseWriter, _ *http.Request) {
			endpoints.WriteProblem(w, http.StatusConflict, "made a new certificate request")
		})
		req, code, err := c.PutSignedCertificate("k1", endpoints.SignedCertificate{})
		Ω(err).To(MatchError(ContainSubstring("made a new certificate request")))
		Ω(code).To(Equal(http.StatusConflict))
		Ω(req).To(BeNil())
	})
	It("PutSignedCertificate refuses an empty uid", func() {
		_, _, err := refused().PutSignedCertificate("", endpoints.SignedCertificate{})
		Ω(err).To(HaveOccurred())
	})
})
