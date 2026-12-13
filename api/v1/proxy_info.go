// Copyright 2026 PgVillage
// Copyright 2015 Sorint.lab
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

package v1

import (
	"time"

	"github.com/pgvillage-tools/orion/internal/util"
)

// ProxyInfo stores all info for a proxy
type ProxyInfo struct {
	// An unique id for this info, used to know when the proxy info
	// has been updated
	InfoUID string `json:"infoUID,omitempty"`

	UID        string
	Generation int64

	// ProxyTimeout is the current proxyTimeout used by the proxy
	// at the time of publishing its state.
	// It's used by the sentinel to know for how much time the
	// proxy should be considered active.
	ProxyTimeout time.Duration

	// Addresses are the addresses clients connect to the proxy with: the keepers add them to the certificate of
	// PostgreSQL, so clients can verify it through the proxy (sslmode=verify-full)
	Addresses []string `json:"addresses,omitempty"`
}

// ProxiesInfo stores inbfo about all Proxies for this cluster
type ProxiesInfo map[string]*ProxyInfo

// DeepCopy returns a copy of the ProxiesInfo resource
func (p *ProxiesInfo) DeepCopy() (dc *ProxiesInfo) {
	return util.DeepCopy(p)
}

// ToSlice converts the ProxiesInfo map into a slice of ProxyInfo resources
func (p ProxiesInfo) ToSlice() ProxiesInfoSlice {
	pis := ProxiesInfoSlice{}
	for _, pi := range p {
		pis = append(pis, pi)
	}
	return pis
}

// ProxiesInfoSlice defines a slice of ProxyInfo resources
type ProxiesInfoSlice []*ProxyInfo

func (p ProxiesInfoSlice) Len() int           { return len(p) }
func (p ProxiesInfoSlice) Less(i, j int) bool { return p[i].UID < p[j].UID }
func (p ProxiesInfoSlice) Swap(i, j int)      { p[i], p[j] = p[j], p[i] }
