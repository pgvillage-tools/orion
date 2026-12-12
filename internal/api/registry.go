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

package api

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/logging"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// The registry of the apis (#327): every api in normal mode publishes where it is and what it serves with, so the
// cli can reach every api of a cluster, e.g. to give them all a new api client intermediate.

const (
	// apiInfoInterval is how often an api publishes its info
	apiInfoInterval = 10 * time.Second
	// apiInfoTTL is how long the info of an api stays without a new one: an api that stopped drops out
	apiInfoTTL = 3 * apiInfoInterval
)

// advertiseAddress returns the address of the api port for clients: advertise (host, or host:port) when set, else the
// hostname of the host; with port when advertise has none
func advertiseAddress(advertise string, port uint) (string, error) {
	if advertise != "" {
		if _, _, err := net.SplitHostPort(advertise); err == nil {
			return advertise, nil
		}
		return net.JoinHostPort(advertise, strconv.FormatUint(uint64(port), decimal)), nil
	}
	host, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("--advertise-address is required: the hostname is unknown: %w", err)
	}
	return net.JoinHostPort(host, strconv.FormatUint(uint64(port), decimal)), nil
}

// apiInfo returns the info of this api at address, for the certificates it serves with now
func (h *Handlers) apiInfo(address string, now time.Time) *apiv1.APIInfo {
	info := &apiv1.APIInfo{UID: address, Address: address, Version: h.version, Seen: now}
	if certs := h.certs.certificates(); len(certs) > 0 {
		info.CertificateSerial = hex.EncodeToString(certs[0].SerialNumber.Bytes())
		info.CertificateNotAfter = certs[0].NotAfter
	}
	for _, ca := range h.certs.clientCAs() {
		info.ClientCASerials = append(info.ClientCASerials, hex.EncodeToString(ca.SerialNumber.Bytes()))
	}
	return info
}

// publishAPIInfo publishes the info of this api at address in registry now, and then every interval, until ctx is
// done. It only logs a failure: the api serves requests without the registry.
func (h *Handlers) publishAPIInfo(ctx context.Context, registry consensus.APIRegistry, address string,
	interval time.Duration) {
	_, logger := logging.GetLogComponent(ctx, logging.WebApiComponent)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failing := false
	for {
		storeCtx, cancel := storeContext(ctx, h.storeTimeout)
		err := registry.SetAPIInfo(storeCtx, h.apiInfo(address, time.Now()), apiInfoTTL)
		cancel()
		switch {
		case err != nil && !failing:
			logger.Warn().AnErr(keyError, err).Str("address", address).
				Msg("failed to publish this api in the store: the cli may not find it")
		case err == nil && failing:
			logger.Info().Str("address", address).Msg("published this api in the store again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// APIsRoutes returns the route of the list of apis
func (h *Handlers) APIsRoutes() []Route {
	return []Route{{endpoints.APIsEndPoint.Route(endpoints.MethodGet), h.APIsHandler}}
}

// APIsHandler returns the apis of the cluster, sorted on uid; none with a store that has no registry
func (h *Handlers) APIsHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := storeContext(r.Context(), h.storeTimeout)
	defer cancel()
	apis := apiv1.APIsInfo{}
	if registry, ok := h.client.(consensus.APIRegistry); ok {
		found, err := registry.GetAPIsInfo(ctx)
		if err != nil {
			handleError(ctx, err, w, "failed to get the apis")
			return
		}
		if found != nil {
			apis = found
		}
	}
	h.writeJSON(ctx, w, apis)
}
