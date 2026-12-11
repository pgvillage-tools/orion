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
	"net/http"
	"time"

	apiv1 "github.com/pgvillage-tools/orion/api/v1"
	endpoints "github.com/pgvillage-tools/orion/pkg/api_endpoints"
)

// FailKeeperRoutes returns the routes to be added for the FailKeeper code
func (h *Handlers) FailKeeperRoutes() []Route {
	return []Route{
		{endpoints.FailKeeperEndPoint.Route(endpoints.MethodPost), h.FailKeeperHandler},
	}
}

// FailKeeperHandler marks a keeper as failed (POST .../keepers/{uid}/actions/fail), so the sentinel fails over when it
// runs the primary
func (h *Handlers) FailKeeperHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancelFunc := context.WithDeadline(r.Context(), time.Now().Add(h.storeTimeout))
	defer cancelFunc()

	keeperID := r.PathValue("uid")

	_, err := updateClusterData(ctx, h.client, func(cd *apiv1.Data) (*apiv1.Data, error) {
		if cd == nil || cd.Cluster == nil || cd.Cluster.Spec == nil {
			return nil, statusError{status: http.StatusNotFound, err: errors.New("there is no cluster yet")}
		}
		newCd := cd.DeepCopy()
		keeperInfo := newCd.Keepers[keeperID]
		if keeperInfo == nil {
			return nil, statusError{status: http.StatusNotFound,
				err: errors.New("keeper " + keeperID + " doesn't exist")}
		}
		// The sentinel treats a failed keeper as failed for one check only: when no other keeper can take over the
		// primary in that check, the primary stays. So refuse to fail the primary when nothing can take over.
		if !canFailOver(newCd, keeperInfo) {
			return nil, statusError{status: http.StatusConflict, err: errors.New("keeper " + keeperID +
				" runs the primary, and no other keeper can take over now (it needs a healthy keeper with a " +
				"healthy, converged database on the same timeline)")}
		}
		keeperInfo.Status.ForceFail = true
		return newCd, nil
	})
	if err != nil {
		writeUpdateError(ctx, w, err, "failed to fail the keeper")
		return
	}
	writeAccepted(w)
}

// canFailOver returns whether failing keeper can lead to a failover: true when keeper doesn't run the primary, or
// when another keeper could take over (it is healthy, and its database is healthy, converged and on the timeline of
// the primary). It is a pre-check of what the sentinel requires, not all of it (e.g. the lag and can-be-master).
func canFailOver(cd *apiv1.Data, keeper *apiv1.Keeper) bool {
	if cd.Cluster == nil {
		return true
	}
	primary, ok := cd.DBs[cd.Cluster.Status.Master]
	if !ok || primary == nil || primary.Spec == nil || primary.Spec.KeeperUID != keeper.UID {
		// not the primary (or no primary at all): nothing to fail over
		return true
	}
	for _, db := range cd.DBs {
		if db == nil || db.Spec == nil || db.UID == primary.UID {
			continue
		}
		k, ok := cd.Keepers[db.Spec.KeeperUID]
		if !ok || k == nil || !k.Status.Healthy {
			continue
		}
		if db.Status.Healthy && db.Status.CurrentGeneration == db.Generation &&
			db.Status.TimelineID == primary.Status.TimelineID {
			return true
		}
	}
	return false
}
