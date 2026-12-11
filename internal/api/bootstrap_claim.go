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
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/pgvillage-tools/orion/internal/consensus"
	"github.com/pgvillage-tools/orion/internal/logging"
)

// The claim on the PKI (#327): the first api that bootstraps claims the PKI of the cluster in the store, with the
// fingerprint of its root. An api in bootstrap mode that finds a claim refuses to make a CA of its own: the other
// apis join the PKI of the first one. See docs/api/bootstrap-design.md, "Several apis".

// rootFingerprint returns the SHA-256 fingerprint of the DER of root, in hex
func rootFingerprint(root *x509.Certificate) string {
	sum := sha256.Sum256(root.Raw)
	return hex.EncodeToString(sum[:])
}

// errPKIClaimed is the detail of a bootstrap that would make a second CA
const errPKIClaimed = "the PKI of this cluster was bootstrapped already, by another api (root %s): this api must " +
	"join it instead of making a CA of its own"

// storeContext returns ctx with the deadline of the store calls (none when timeout isn't set)
func storeContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

// claimError returns the bootstrap error of a store error of the claim: the request may succeed when retried
func claimError(err error) *bootstrapError {
	return &bootstrapError{status: http.StatusServiceUnavailable,
		detail: "failed to read or write the claim on the PKI in the store: " + err.Error()}
}

// checkUnclaimed returns an error when another root has the claim on the PKI; the caller holds the mutex
func (b *bootstrapper) checkUnclaimed(ctx context.Context) *bootstrapError {
	if b.claimer == nil {
		return nil
	}
	ctx, cancel := storeContext(ctx, b.storeTimeout)
	defer cancel()
	claim, err := b.claimer.PKIClaim(ctx)
	if err != nil {
		return claimError(err)
	}
	if claim != "" {
		return &bootstrapError{status: http.StatusConflict, detail: fmt.Sprintf(errPKIClaimed, claim)}
	}
	return nil
}

// claim claims the PKI for the root with fingerprint fp, after it noted fp in the state (so a restart of the api
// before the bootstrap is done releases it); the caller holds the mutex and checked that there is a claimer
func (b *bootstrapper) claim(ctx context.Context, fp string) *bootstrapError {
	state, err := readBootstrapState(b.dir)
	if err == nil {
		state.ClaimedRoot = fp
		err = writeBootstrapState(b.dir, state)
	}
	if err != nil {
		return &bootstrapError{status: http.StatusInternalServerError,
			detail: "failed to store the bootstrap state: " + err.Error()}
	}
	ctx, cancel := storeContext(ctx, b.storeTimeout)
	defer cancel()
	claim, err := b.claimer.ClaimPKI(ctx, fp)
	if err != nil {
		return claimError(err)
	}
	if claim != fp {
		return &bootstrapError{status: http.StatusConflict, detail: fmt.Sprintf(errPKIClaimed, claim)}
	}
	return nil
}

// releaseClaim releases the claim of an earlier bootstrap of this api that didn't finish (state.ClaimedRoot), when
// the api starts in bootstrap mode again: that root was never handed over, or the bootstrap was redone with
// --rebootstrap
func releaseClaim(ctx context.Context, claimer consensus.PKIClaimer, timeout time.Duration, fp string) error {
	if claimer == nil || fp == "" {
		return nil
	}
	_, logger := logging.GetLogComponent(ctx, logging.WebApiComponent)
	ctx, cancel := storeContext(ctx, timeout)
	defer cancel()
	if err := claimer.ReleasePKIClaim(ctx, fp); err != nil {
		return fmt.Errorf("failed to release the claim on the PKI of an earlier bootstrap of this api: %w", err)
	}
	logger.Info().Str("root", fp).Msg("released the claim on the PKI of an earlier bootstrap of this api that " +
		"didn't finish")
	return nil
}
