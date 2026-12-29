// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package action_kit_sdk

import (
	"sync"

	"github.com/steadybit/action-kit/go/action_kit_api/v2"
)

// osInfoRunLimit is how many runs osInfoRuns remembers. A run that is forgotten while it still prepares targets gets
// the OS information once more, which does no harm.
const osInfoRunLimit = 100

// osInfoRuns remembers the runs that already got the OS information Message from this extension, so that a run with
// many targets gets it once instead of once per target.
var osInfoRuns = recentRuns{limit: osInfoRunLimit}

type recentRuns struct {
	mu    sync.Mutex
	limit int
	seen  map[int]struct{}
	order []int
}

// osInfoNotYetSent reports whether the run of a Prepare should get the OS information, and remembers that it got it.
// Without the run's id, e.g. from an older agent, every Prepare gets it, as before.
func osInfoNotYetSent(executionContext *action_kit_api.ExecutionContext) bool {
	if executionContext == nil || executionContext.ExecutionId == nil {
		return true
	}
	return osInfoRuns.add(*executionContext.ExecutionId)
}

// add remembers a run and reports whether it was new. The oldest run is forgotten once more than limit are known.
func (r *recentRuns) add(run int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[int]struct{}{}
	}
	if _, ok := r.seen[run]; ok {
		return false
	}
	r.seen[run] = struct{}{}
	r.order = append(r.order, run)
	if len(r.order) > r.limit {
		delete(r.seen, r.order[0])
		r.order = r.order[1:]
	}
	return true
}
