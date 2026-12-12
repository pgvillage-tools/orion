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
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/pki"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
	"github.com/spf13/cobra"
)

var cmdPKISign = &cobra.Command{
	Use:   "sign",
	RunE:  runPKISign,
	Args:  cobra.NoArgs,
	Short: "Sign the pending certificate requests of the keepers",
	Long: `Sign the pending certificate requests of the keepers, for the server certificates of PostgreSQL.

Every keeper makes its own private key, which never leaves its host, and puts a certificate request
in the store: when it has no certificate yet, when a name it needs is missing from its certificate,
or when its certificate nears its expiry. This command gets the pending requests through the api,
signs them with the postgres intermediate, and gives the certificates back to the api, which stores
them for the keepers.

The postgres intermediate is created (signed by the root) when the PKI doesn't have it yet. It only
signs certificates of PostgreSQL, so a certificate of a keeper can never pass as the api.

The certificates get the names in the requests. Check them with --dry-run first: it lists the
pending requests without signing them. To sign without anyone at a terminal, e.g. from a timer on
the host with the CA keys, give the passphrase with --ca-passphrase-file or ORIONCLI_CA_PASSPHRASE.`,
}

var pkiSignOpts struct {
	leafValidity         string
	intermediateValidity string
	caPassphraseFile     string
	dryRun               bool
}

func init() {
	flags := cmdPKISign.Flags()
	flags.StringVar(&pkiSignOpts.leafValidity, "leaf-validity", "1y",
		"validity of the certificates (e.g. 1y, 90d, 2160h)")
	flags.StringVar(&pkiSignOpts.intermediateValidity, "intermediate-validity", "3y",
		"validity of the postgres intermediate, when it is created (e.g. 3y, 1000d)")
	flags.StringVar(&pkiSignOpts.caPassphraseFile, "ca-passphrase-file", "",
		"file with the passphrase for the CA keys (- for stdin; default: "+envCAPassphrase+", else a prompt)")
	flags.BoolVar(&pkiSignOpts.dryRun, "dry-run", false, "list the pending requests, without signing them")
	cmdPKI.AddCommand(cmdPKISign)
}

// requestNames returns the names in a certificate request, or why it can't be signed
func requestNames(req *apiv1.CertificateRequest) (string, error) {
	_, names, err := pki.ParsePostgresRequest(req.Request)
	if err != nil {
		return "", err
	}
	return strings.Join(names, ", "), nil
}

// errNotSigned is returned when one or more requests couldn't be signed
var errNotSigned = errors.New("not every certificate request was signed")

func runPKISign(_ *cobra.Command, _ []string) error {
	files, err := cliTLSFiles()
	if err != nil {
		return err
	}
	leafValidity, err := pki.ParseValidity(pkiSignOpts.leafValidity)
	if err != nil {
		return fmt.Errorf("--leaf-validity: %w", err)
	}
	intermediateValidity, err := pki.ParseValidity(pkiSignOpts.intermediateValidity)
	if err != nil {
		return fmt.Errorf("--intermediate-validity: %w", err)
	}
	apiClient, err := defaultAPIClient()
	if err != nil {
		return err
	}
	requests, code, err := apiClient.GetCertificateRequests()
	if err != nil {
		return apiError("failed to get the certificate requests", code, err)
	}
	var pending apiv1.CertificateRequests
	for _, req := range requests {
		if req.Pending() {
			pending = append(pending, req)
		}
	}
	if len(pending) == 0 {
		stdout("There are no pending certificate requests")
		return nil
	}
	for _, req := range pending {
		names, nameErr := requestNames(req)
		if nameErr != nil {
			names = "can't be signed: " + nameErr.Error()
		}
		stdout("Keeper %s requested a certificate at %s for: %s", req.UID, req.RequestTime.Format(time.RFC3339),
			names)
	}
	if pkiSignOpts.dryRun {
		return nil
	}
	passphrase, err := existingCAPassphrase(pkiSignOpts.caPassphraseFile)
	if err != nil {
		return err
	}
	opts := pki.SignPostgresRequestOptions{CLIDir: filepath.Dir(files.CertFile), CAPassphrase: passphrase,
		LeafExpiry: leafValidity, IntermediateExpiry: intermediateValidity}
	failed := 0
	for _, req := range pending {
		if err = signRequest(apiClient, opts, req); err != nil {
			stderr("keeper %s: %v", req.UID, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%w: %d of %d failed", errNotSigned, failed, len(pending))
	}
	return nil
}

// certificateAPI is what signRequest needs of the api
type certificateAPI interface {
	PutSignedCertificate(uid string, cert endpoints.SignedCertificate) (*apiv1.CertificateRequest, int, error)
}

// signRequest signs the request of a keeper and gives the certificate to the api
func signRequest(apiClient certificateAPI, opts pki.SignPostgresRequestOptions, req *apiv1.CertificateRequest) error {
	opts.Request = req.Request
	signed, err := pki.SignPostgresRequest(opts)
	if err != nil {
		return fmt.Errorf("failed to sign the certificate request: %w", err)
	}
	if signed.CreatedIntermediate {
		stdout("Created the intermediate %s in %s", pki.PostgresIntermediate,
			filepath.Join(opts.CLIDir, pki.CLICADir, pki.PostgresIntermediate))
	}
	_, code, err := apiClient.PutSignedCertificate(req.UID, endpoints.SignedCertificate{Request: req.Request,
		Chain: signed.Chain, Root: signed.Root})
	if code == http.StatusConflict {
		return fmt.Errorf("the keeper made a new request in the meantime: run this again (%w)", err)
	}
	if err != nil {
		return apiError("the api didn't take the certificate", code, err)
	}
	stdout("Signed the certificate of keeper %s: valid until %s (serial %x)", req.UID,
		signed.Certificate.NotAfter.Format(time.RFC3339), signed.Certificate.SerialNumber)
	return nil
}
