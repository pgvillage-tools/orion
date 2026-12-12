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
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	client "github.com/pgvillage-tools/orion/pkg/api_client"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var cmdProbe = &cobra.Command{
	Use:   "probe",
	RunE:  runProbe,
	Args:  cobra.NoArgs,
	Short: "Show the mode and health of the api, from its probe port",
	Long: `Show the mode and health of the api on --host, from its probe port (--probe-port, plain HTTP,
no authentication): whether it is live (/livez), ready (/readyz: not starting or stopping, and its
store answers), and its mode (/status): bootstrap (waiting for orion-cli bootstrap) or normal.

It needs no certificates, so it also works before the bootstrap. It exits with an error when the api
isn't ready; with --wait, it waits up to that long for it first, e.g. in a script that starts the api
and then bootstraps it.`,
}

var probeOpts struct {
	probePort uint16
	format    string
	wait      time.Duration
}

// probeInterval is how often probe --wait checks the api
const probeInterval = time.Second

// errNotReady is returned when the api isn't ready
var errNotReady = errors.New("the api isn't ready")

func init() {
	flags := cmdProbe.Flags()
	flags.Uint16Var(&probeOpts.probePort, "probe-port", defaultProbePort, "probe port of the api")
	flags.StringVarP(&probeOpts.format, "format", "f", "", "output format: json, or text (the default)")
	flags.DurationVar(&probeOpts.wait, "wait", 0, "wait up to this long for the api to be ready (e.g. 1m)")
	CmdCLI.AddCommand(cmdProbe)
}

// probeResult is what probe found, also its JSON output
type probeResult struct {
	Address string `json:"address"`
	Live    bool   `json:"live"`
	Ready   bool   `json:"ready"`
	// Mode is bootstrap or normal; empty when the api didn't answer
	Mode string `json:"mode,omitempty"`
}

// probeAPI asks the probe port of the api on conn
func probeAPI(conn client.Connection, address string) probeResult {
	result := probeResult{Address: address}
	_, err := conn.Live()
	result.Live = err == nil
	if !result.Live {
		return result
	}
	_, err = conn.Ready()
	result.Ready = err == nil
	if mode, _, modeErr := conn.Mode(); modeErr == nil {
		result.Mode = mode.Mode
	}
	return result
}

func runProbe(c *cobra.Command, _ []string) error {
	host := viper.GetString(flagHost)
	address := net.JoinHostPort(host, strconv.Itoa(int(probeOpts.probePort)))
	conn := client.NewConnection(endpoints.HTTP, host, probeOpts.probePort, viper.GetDuration(flagTimeout))
	result := probeAPI(conn, address)
	if !result.Ready && probeOpts.wait > 0 {
		ctx := c.Context()
		deadline := time.NewTimer(probeOpts.wait)
		defer deadline.Stop()
		ticker := time.NewTicker(probeInterval)
		defer ticker.Stop()
	wait:
		for !result.Ready {
			select {
			case <-deadline.C:
				break wait
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				result = probeAPI(conn, address)
			}
		}
	}
	if err := printProbe(result); err != nil {
		return err
	}
	if !result.Ready {
		return errNotReady
	}
	return nil
}

// printProbe prints result as text or JSON (--format)
func printProbe(result probeResult) error {
	if probeOpts.format == "json" {
		output, err := json.MarshalIndent(result, "", "\t")
		if err != nil {
			return fmt.Errorf("failed to marshal the result: %w", err)
		}
		stdout("%s", output)
		return nil
	}
	yesNo := map[bool]string{true: "yes", false: "no"}
	mode := result.Mode
	if mode == "" {
		mode = "unknown"
	}
	stdout("Probe port: %s", result.Address)
	stdout("Live:       %s", yesNo[result.Live])
	stdout("Ready:      %s", yesNo[result.Ready])
	stdout("Mode:       %s", mode)
	return nil
}
