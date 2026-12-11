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

package cli_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	client "github.com/pgvillage-tools/orion/pkg/api_client"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	"github.com/pgvillage-tools/orion/tests/helpers"
)

var _ = Describe("several apis for one cluster: joining the PKI of the first api", Ordered, func() {
	tc := helpers.WithOwnStore()

	const secret, secret2, secret3 = "orion-e2e-join-secret-1", "orion-e2e-join-secret-2", "orion-e2e-join-secret-3"

	modeOf := func(probe client.Connection) string {
		GinkgoHelper()
		mode, _, err := probe.Mode()
		Ω(err).NotTo(HaveOccurred())
		return mode.Mode
	}

	It("bootstraps the first api", func(ctx context.Context) {
		tc.RunAPIInBootstrapMode(ctx, secret)
		out, code := tc.Bootstrap(ctx, secret)
		Ω(code).To(Equal(0), out)
	})
	It("joins a second api to the PKI of the first one, with the CA of the cli", func(ctx context.Context) {
		_, probe := tc.RunExtraAPIInBootstrapMode(ctx, "api2", secret2)
		Ω(modeOf(probe)).To(Equal(endpoints.ModeBootstrap))

		out, code := tc.JoinAPI(ctx, "api2", secret2)
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("Signed the certificate of the api, for "))
		Ω(out).To(ContainSubstring("the join is done"))
		Ω(modeOf(probe)).To(Equal(endpoints.ModeNormal))
	})
	It("lets the cli use the second api with the same client certificate", func(ctx context.Context) {
		out, code := tc.CLIOn(ctx, "api2", "connect")
		Ω(code).To(Equal(0), out)
		Ω(out).To(ContainSubstring("Connected to the api as orion-cli (client-certificate)"))
	})
	It("shares the cluster between the apis: a cluster created on one is there on the other", func(ctx context.Context) {
		out, code := tc.CLIOn(ctx, "api2", "init")
		Ω(code).To(Equal(0), out)
		_, _, err := tc.APIClient.GetClusterSpec()
		Ω(err).NotTo(HaveOccurred(), "the first api reads the cluster the second one created")
	})
	It("refuses a new PKI on a third api: it would make a second CA", func(ctx context.Context) {
		_, probe := tc.RunExtraAPIInBootstrapMode(ctx, "api3", secret3)
		out, code := tc.BootstrapOn(ctx, "api3", secret3)
		Ω(code).To(Equal(1), out)
		Ω(out).To(ContainSubstring("the PKI of this cluster was bootstrapped already"))
		Ω(modeOf(probe)).To(Equal(endpoints.ModeBootstrap))
	})
})
