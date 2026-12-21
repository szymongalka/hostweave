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
			return resp, errors.New("żadna zmiana nie czeka na potwierdzenie")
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
			return resp, errors.New("bez zmian, tak już jest ustawione")
		}
		if acc.Prev == nil { // kolejna zmiana w czasie próby nadal cofa się do ostatniej potwierdzonej
			prev := acc.Cur
			acc.Prev, acc.Since = &prev, now.UnixNano()
		}
		acc.Cur, acc.Until = next, now.Add(mesh.TrialTime).UnixNano()
		resp = mesh.ChangeResult{ID: id, Until: acc.Until}
		time.AfterFunc(mesh.TrialTime+100*time.Millisecond, a.poke)
	}
	acc.Updated = mesh.Stamp(acc.Updated + 1) // następny numer jest zarezerwowany dla cofnięcia
	a.state.Access = acc
	a.save()
	a.poke()
	return resp, nil
}

// allApplied nie pozwala utrwalić zmiany, po której któryś host zamilkł albo jej nie wdrożył.
func (a *Agent) allApplied(acc mesh.Access, now time.Time) error {
	start := time.Unix(0, acc.Since)
	for _, h := range a.state.Active() {
		seen := a.seen[h.ID]
		if seen.IsZero() { // po restarcie agenta nie wiemy, kto milczał już wcześniej
			seen = a.started
		}
		if h.ID != a.Local.ID && now.Sub(seen) > mesh.Silence {
			if seen.After(start.Add(-mesh.Silence)) {
				return fmt.Errorf("host %s przestał odpowiadać po zmianie; poczekaj, aż wróci, albo pozwól jej się cofnąć", h.Name)
			}
			continue // był niedostępny już wcześniej
		}
		if a.status[h.ID].Policy != acc.Updated {
			return fmt.Errorf("host %s jeszcze nie wdrożył zmiany; spróbuj za chwilę", h.Name)
		}
	}
	return nil
}

// settle utrwala cofnięcie po terminie.
func (a *Agent) settle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if acc, ok := a.state.Access.Settle(time.Now()); ok {
		log.Print("brak potwierdzenia, przywrócono poprzednią konfigurację dostępu")
		a.state.Access = acc
		a.save()
	}
}
