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

package cmd

import (
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

var _ = Describe("apis", func() {
	var api *fakeAPI
	BeforeEach(func() {
		api = newFakeAPI()
	})

	handleAPIs := func(apis apiv1.APIsInfo) {
		api.handle(endpoints.APIsEndPoint.Route(endpoints.MethodGet), func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, apis, "")
		})
	}
	testAPIs := apiv1.APIsInfo{
		{UID: "api1:8443", Address: "api1:8443", CertificateSerial: "0a1b", Version: "v1.0.0",
			CertificateNotAfter: time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC), ClientCASerials: []string{"c1", "c2"},
			Seen: time.Now().Add(-3 * time.Second)},
		{UID: "api2:8443", Address: "api2:8443", CertificateSerial: "0c2d", Seen: time.Now()},
	}

	It("lists the apis in a table", func() {
		handleAPIs(testAPIs)
		out, _, err := api.run("apis")
		Expect(err).NotTo(HaveOccurred())
		Expect(out).To(MatchRegexp(`ADDRESS\s+CERTIFICATE\s+EXPIRES\s+CLIENT CAS\s+VERSION\s+SEEN`))
		Expect(out).To(MatchRegexp(`api1:8443\s+0a1b\s+2027-12-01\s+c1,c2\s+v1.0.0\s+\d+s ago`))
		Expect(out).To(ContainSubstring("api2:8443"))
	})
	It("lists them as JSON", func() {
		handleAPIs(testAPIs)
		out, _, err := api.run("apis", "--format", "json")
		Expect(err).NotTo(HaveOccurred())
		Expect(out).To(ContainSubstring(`"address": "api2:8443"`))
	})
	It("says when there are none", func() {
		handleAPIs(apiv1.APIsInfo{})
		out, _, err := api.run("apis")
		Expect(err).NotTo(HaveOccurred())
		Expect(out).To(ContainSubstring("No apis in the store"))
	})
	It("fails when the api fails", func() {
		api.handle(endpoints.APIsEndPoint.Route(endpoints.MethodGet), func(w http.ResponseWriter, _ *http.Request) {
			endpoints.WriteProblem(w, http.StatusInternalServerError, "store down")
		})
		_, _, err := api.run("apis")
		Expect(err).To(MatchError(ContainSubstring("failed to get the apis")))
	})
})
