// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"log"
	"time"

	"hostweave/internal/mesh"
)

func (a *Agent) policy(q mesh.Change) (mesh.ChangeResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	acc := a.state.Access
	acc, _ = acc.Settle(now)
	var resp mesh.ChangeResult
	switch q.Action {
	case "confirm", "revert":
		if acc.Prev == nil {
			return resp, errors.New("no change is waiting for confirmation")
		}
		if q.Action == "confirm" {
			if err := a.allApplied(acc, now); err != nil {
				return resp, err
			}
		} else {
			acc.Cur = *acc.Prev
		}
		acc.Prev, acc.Since, acc.Until = nil, 0, 0
	default:
		next, id, err := q.Apply(acc.Cur, a.state)
		if err != nil {
			return resp, err
		}
		if next.Equal(acc.Cur) {
			return resp, errors.New("nothing to change, it is already set this way")
		}
		if acc.Prev == nil { // another change during the trial still reverts to the last confirmed one
			prev := acc.Cur
			acc.Prev, acc.Since = &prev, now.UnixNano()
		}
		acc.Cur, acc.Until = next, now.Add(mesh.TrialTime).UnixNano()
		resp = mesh.ChangeResult{ID: id, Until: acc.Until}
		time.AfterFunc(mesh.TrialTime+100*time.Millisecond, a.poke)
	}
	acc.Updated = mesh.Stamp(acc.Updated + 1) // the next number is reserved for the revert
	a.state.Access = acc
	a.save()
	a.poke()
	return resp, nil
}

// allApplied blocks confirming a change after which a host went silent or which a host has not applied.
func (a *Agent) allApplied(acc mesh.Access, now time.Time) error {
	start := time.Unix(0, acc.Since)
	for _, h := range a.state.Active() {
		seen := a.seen[h.ID]
		if seen.IsZero() { // after an agent restart we cannot tell who was silent before
			seen = a.started
		}
		if h.ID != a.Local.ID && now.Sub(seen) > mesh.Silence {
			if seen.After(start.Add(-mesh.Silence)) {
				return fmt.Errorf("host %s stopped responding after the change; wait until it returns or let the change revert", h.Name)
			}
			continue // it was unavailable before the change
		}
		if a.status[h.ID].Policy != acc.Updated {
			return fmt.Errorf("host %s has not applied the change yet; try again in a moment", h.Name)
		}
	}
	return nil
}

// settle records the revert after the deadline.
func (a *Agent) settle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if acc, ok := a.state.Access.Settle(time.Now()); ok {
		log.Print("not confirmed, restored the previous access policy")
		a.state.Access = acc
		a.save()
	}
}
