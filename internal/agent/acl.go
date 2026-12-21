// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// aclMark to treść zastana w Incusie po wdrożeniu danej wersji; pusta oznacza wykonane usunięcie.
// Każda inna treść jest edycją użytkownika.
type aclMark struct {
	Body    string
	Version int64
}

const aclUnread = "?" // wdrożone, ale treści nie udało się jeszcze odczytać

// planACLs zapisuje w stanie zmiany użytkownika i zwraca wpisy, które trzeba wdrożyć w Incusie. Wymaga a.mu.
func (a *Agent) planACLs(cur map[string]mesh.ACL) (todo []mesh.ACL, err error) {
	names := map[string]bool{}
	for _, l := range []map[string]mesh.ACL{cur, a.state.ACLs} {
		for n := range l {
			names[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		here, exists := cur[n]
		want, shared := a.state.ACLs[n]
		mark, managed := a.acls[n]
		body := here.Body()
		switch {
		case !exists && want.Deleted:
			a.acls[n] = aclMark{"", want.Updated}
		case !exists && managed && mark.Body != "":
			want.Deleted, want.Updated = true, mesh.Stamp(want.Updated)
			a.state.ACLs[n] = want
			a.acls[n] = aclMark{"", want.Updated}
		case !exists:
			todo = append(todo, want)
		case managed && mark.Body == aclUnread:
			a.acls[n] = aclMark{body, mark.Version}
		case managed && body != mark.Body, !shared:
			here.Updated = mesh.Stamp(want.Updated)
			a.state.ACLs[n] = here
			a.acls[n] = aclMark{body, here.Updated}
		case !want.Deleted && body == want.Body():
			a.acls[n] = aclMark{body, want.Updated}
		case !managed:
			err = errors.Join(err, fmt.Errorf("%s ma tu inną treść niż w sieci; zmień nazwę albo uzgodnij treść", n))
		case mark.Version != want.Updated:
			todo = append(todo, want)
		}
	}
	return todo, err
}

func (a *Agent) syncACLs() error {
	var list []mesh.ACL
	if err := incus.Call("GET", incus.ACLPath+"?recursion=1", nil, &list); err != nil {
		return err
	}
	cur := map[string]mesh.ACL{}
	for _, c := range list {
		cur[c.Name] = c
	}
	a.mu.Lock()
	todo, err := a.planACLs(cur)
	a.save()
	a.mu.Unlock()
	for _, c := range todo {
		_, exists := cur[c.Name]
		if e := incus.ApplyACL(c, exists); e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", c.Name, e))
		} else if c.Deleted {
			a.acls[c.Name] = aclMark{"", c.Updated}
		} else {
			mark := aclMark{aclUnread, c.Updated}
			var now mesh.ACL // Incus może zapisać reguły w innej postaci
			if incus.Call("GET", incus.ACLPath+"/"+url.PathEscape(c.Name), nil, &now) == nil {
				mark.Body = now.Body()
			}
			a.acls[c.Name] = mark
		}
	}
	if !maps.Equal(a.aclsSaved, a.acls) {
		e := system.WriteJSON("acls.json", a.acls)
		if e == nil {
			a.aclsSaved = maps.Clone(a.acls)
		}
		err = errors.Join(err, e)
	}
	return err
}
