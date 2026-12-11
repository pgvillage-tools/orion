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
	"errors"
	"fmt"
	"net/http"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	"github.com/pgvillage-tools/orion/internal/consensus"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// clusterDataTries is how often an action reads, changes and writes the cluster data, when a sentinel or a keeper
// wrote it in between: the sentinel writes it every few seconds, so one conflict is normal
const clusterDataTries = 3

// updateClusterData reads the cluster data, and has change return the new cluster data (a changed copy; nil to write
// nothing). It writes that only when the cluster data didn't change since it was read, and otherwise tries again,
// clusterDataTries times in all. change returns a statusError to stop with that status. It returns whether it wrote.
func updateClusterData(ctx context.Context, client consensus.Store,
	change func(cd *apiv1.Data) (*apiv1.Data, error)) (bool, error) {
	var err error
	for range clusterDataTries {
		cd, pair, getErr := client.GetClusterData(ctx)
		if getErr != nil {
			return false, fmt.Errorf("failed to get cluster data: %w", getErr)
		}
		newCd, changeErr := change(cd)
		if changeErr != nil || newCd == nil {
			return false, changeErr
		}
		if _, err = client.AtomicPutClusterData(ctx, newCd, pair); !errors.Is(err, consensus.ErrKeyModified) {
			return err == nil, err
		}
	}
	return false, statusError{status: http.StatusConflict, err: fmt.Errorf(
		"the cluster data changed %d times while changing it; try again: %w", clusterDataTries, err)}
}

// writeUpdateError answers the error of updateClusterData: its status for a statusError, else a 500 or 503 for a
// failure of the store, with msg
func writeUpdateError(ctx context.Context, w http.ResponseWriter, err error, msg string) {
	var se statusError
	if errors.As(err, &se) {
		endpoints.WriteProblem(w, se.status, se.err.Error())
		return
	}
	handleError(ctx, err, w, msg)
}
