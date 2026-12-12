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

package v1

import "time"

// APIInfo is what an api publishes about itself in the store, so the cli can reach every api of a cluster (#327)
type APIInfo struct {
	// UID identifies the api: its advertise address
	UID string `json:"uid"`
	// Address is where clients reach the api port (host:port)
	Address string `json:"address"`
	// CertificateSerial and CertificateNotAfter are the serial (hex) and the expiry of the certificate it serves with
	CertificateSerial   string    `json:"certificateSerial,omitempty"`
	CertificateNotAfter time.Time `json:"certificateNotAfter,omitzero"`
	// ClientCASerials are the serials (hex) of the api client intermediates it accepts client certificates of
	ClientCASerials []string `json:"clientCASerials,omitempty"`
	// Version is the version of the api
	Version string `json:"version,omitempty"`
	// Seen is when the api published this
	Seen time.Time `json:"seen"`
}

// APIsInfo are the apis of a cluster, sorted on uid
type APIsInfo []*APIInfo
