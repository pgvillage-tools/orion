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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

var _ = Describe("probe", func() {
	var (
		ready atomic.Bool
		// readyAfter makes /readyz answer 200 from that many requests on (0: as ready says)
		readyAfter atomic.Int32
		readyCalls atomic.Int32
		flags      []string
	)

	BeforeEach(func() {
		ready.Store(true)
		readyAfter.Store(0)
		readyCalls.Store(0)
		probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/" + string(endpoints.LiveEndPoint):
				w.WriteHeader(http.StatusOK)
			case "/" + string(endpoints.ReadyEndPoint):
				n := readyCalls.Add(1)
				if ready.Load() || (readyAfter.Load() > 0 && n >= readyAfter.Load()) {
					w.WriteHeader(http.StatusOK)
					return
				}
				endpoints.WriteProblem(w, http.StatusServiceUnavailable, "not ready")
			case "/" + string(endpoints.ModeEndPoint):
				_ = json.NewEncoder(w).Encode(endpoints.ModeResponse{Mode: endpoints.ModeBootstrap})
			default:
				http.NotFound(w, r)
			}
		}))
		DeferCleanup(probe.Close)
		flags = []string{"--host", "127.0.0.1", "--probe-port", portOf(probe), "--timeout", "2s"}
	})

	It("shows a live and ready api and its mode", func() {
		out, _, err := run(append([]string{"probe"}, flags...)...)
		Ω(err).NotTo(HaveOccurred())
		Ω(out).To(MatchRegexp(`Live:\s+yes`))
		Ω(out).To(MatchRegexp(`Ready:\s+yes`))
		Ω(out).To(MatchRegexp(`Mode:\s+bootstrap`))
	})
	It("prints JSON", func() {
		out, _, err := run(append([]string{"probe", "-f", "json"}, flags...)...)
		Ω(err).NotTo(HaveOccurred())
		var result probeResult
		Ω(json.Unmarshal([]byte(out), &result)).To(Succeed())
		Ω(result.Live).To(BeTrue())
		Ω(result.Ready).To(BeTrue())
		Ω(result.Mode).To(Equal(endpoints.ModeBootstrap))
	})
	It("fails when the api isn't ready, after showing it", func() {
		ready.Store(false)
		out, _, err := run(append([]string{"probe"}, flags...)...)
		Ω(err).To(MatchError(errNotReady))
		Ω(out).To(MatchRegexp(`Ready:\s+no`))
	})
	It("waits for the api to be ready with --wait", func() {
		ready.Store(false)
		readyAfter.Store(2)
		out, _, err := run(append([]string{"probe", "--wait", "10s"}, flags...)...)
		Ω(err).NotTo(HaveOccurred())
		Ω(out).To(MatchRegexp(`Ready:\s+yes`))
		Ω(readyCalls.Load()).To(BeNumerically(">=", 2))
	})
	It("gives up after --wait", func() {
		ready.Store(false)
		_, _, err := run(append([]string{"probe", "--wait", "1500ms"}, flags...)...)
		Ω(err).To(MatchError(errNotReady))
	})
	It("shows an api that doesn't answer as not live", func() {
		out, _, err := run("probe", "--host", "127.0.0.1", "--probe-port", "1", "--timeout", "1s")
		Ω(err).To(MatchError(errNotReady))
		Ω(out).To(MatchRegexp(`Live:\s+no`))
		Ω(out).To(MatchRegexp(`Mode:\s+unknown`))
	})
})
