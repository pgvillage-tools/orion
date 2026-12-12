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

package api_client

import (
	"encoding/json"
	"net/http"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// RequestAPICertificate makes the api create a new private key, and returns its certificate request
func (c Connection) RequestAPICertificate(req endpoints.APICertificateRequestRequest) (
	*endpoints.APICertificateRequestResponse, int, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, httpClientError, err
	}
	var resp endpoints.APICertificateRequestResponse
	code, err := c.do(http.MethodPost, endpoints.APICertificateRequestEndPoint, body, contentTypeJSON, &resp)
	if err != nil {
		return nil, code, err
	}
	return &resp, code, nil
}

// PutAPICertificate gives the api the signed certificate for its last request
func (c Connection) PutAPICertificate(cert endpoints.APICertificate) (*endpoints.APICertificateResponse, int, error) {
	body, err := json.Marshal(cert)
	if err != nil {
		return nil, httpClientError, err
	}
	var resp endpoints.APICertificateResponse
	code, err := c.do(http.MethodPut, endpoints.APICertificateEndPoint, body, contentTypeJSON, &resp)
	if err != nil {
		return nil, code, err
	}
	return &resp, code, nil
}

// PutAPIClientCA gives the api a new api client intermediate
func (c Connection) PutAPIClientCA(ca endpoints.APIClientCA) (*endpoints.APIClientCAResponse, int, error) {
	body, err := json.Marshal(ca)
	if err != nil {
		return nil, httpClientError, err
	}
	var resp endpoints.APIClientCAResponse
	code, err := c.do(http.MethodPut, endpoints.APIClientCAEndPoint, body, contentTypeJSON, &resp)
	if err != nil {
		return nil, code, err
	}
	return &resp, code, nil
}

// GetCertificateRequests returns the certificate requests of the keepers, sorted on uid
func (c Connection) GetCertificateRequests() (list apiv1.CertificateRequests, httpCode int, err error) {
	httpCode, err = c.Get(endpoints.CertificateRequestsEndPoint, &list)
	return list, httpCode, err
}

// PutSignedCertificate gives the api the certificate the cli signed for the request of keeper uid
func (c Connection) PutSignedCertificate(uid string, cert endpoints.SignedCertificate) (*apiv1.CertificateRequest,
	int, error) {
	ep, err := endpoints.CertificateRequestEndPoint.Specific(map[string]string{"uid": uid})
	if err != nil {
		return nil, httpClientError, err
	}
	body, err := json.Marshal(cert)
	if err != nil {
		return nil, httpClientError, err
	}
	var resp apiv1.CertificateRequest
	code, err := c.do(http.MethodPut, ep, body, contentTypeJSON, &resp)
	if err != nil {
		return nil, code, err
	}
	return &resp, code, nil
}
