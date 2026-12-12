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
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var cmdAPIs = &cobra.Command{
	Use:   "apis",
	RunE:  runAPIs,
	Args:  cobra.NoArgs,
	Short: "List the apis of the cluster",
	Long: `List the apis of the cluster: every api in normal mode publishes in the store where clients reach
it (its --advertise-address), the serial and the expiry of the certificate it serves with, and the
api client intermediates it accepts client certificates of. An api that stops drops out of the list
within 30 seconds.`,
}

var apisOpts struct {
	format string
}

func init() {
	cmdAPIs.Flags().StringVarP(&apisOpts.format, "format", "f", "", "output format: json, or text (the default)")
	CmdCLI.AddCommand(cmdAPIs)
}

func runAPIs(_ *cobra.Command, _ []string) error {
	apiClient, err := defaultAPIClient()
	if err != nil {
		return err
	}
	apis, code, err := apiClient.GetAPIs()
	if err != nil {
		return apiError("failed to get the apis", code, err)
	}
	if apisOpts.format == "json" {
		output, marshalErr := json.MarshalIndent(apis, "", "\t")
		if marshalErr != nil {
			return fmt.Errorf("failed to marshal the apis: %w", marshalErr)
		}
		stdout("%s", output)
		return nil
	}
	if len(apis) == 0 {
		stdout("No apis in the store (an api publishes itself once it is in normal mode)")
		return nil
	}
	tabOut := newTabPrinter()
	tabOut.printf("ADDRESS\tCERTIFICATE\tEXPIRES\tCLIENT CAS\tVERSION\tSEEN\n")
	for _, a := range apis {
		tabOut.printf("%s\t%s\t%s\t%s\t%s\t%s ago\n", a.Address, a.CertificateSerial,
			a.CertificateNotAfter.Format(time.DateOnly), strings.Join(a.ClientCASerials, ","), a.Version,
			time.Since(a.Seen).Round(time.Second))
	}
	tabOut.flush()
	return tabOut.err
}
