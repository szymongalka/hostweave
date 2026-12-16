// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
)

// ACL to reguły sieciowe Incusa. Edytuje się je w webui dowolnego hosta, a agenci powielają zmianę.
type ACL struct {
	Name, Description string
	Config            map[string]string
	Ingress, Egress   []map[string]string
	Updated           int64
	Deleted           bool
}

// aclMark to treść zastana w Incusie po wdrożeniu danej wersji; pusta oznacza wykonane usunięcie.
// Każda inna treść jest edycją użytkownika.
type aclMark struct {
	Body    string
	Version int64
}

const (
	aclPath   = "/1.0/network-acls"
	aclUnread = "?" // wdrożone, ale treści nie udało się jeszcze odczytać
)

func (c ACL) body() string {
	list := func(l []map[string]string) []map[string]string { return append([]map[string]string{}, l...) }
	cfg := map[string]string{}
	maps.Copy(cfg, c.Config)
	b, _ := json.Marshal(map[string]any{"description": c.Description, "config": cfg, "ingress": list(c.Ingress), "egress": list(c.Egress)})
	return string(b)
}

// planACLs zapisuje w stanie zmiany użytkownika i zwraca wpisy, które trzeba wdrożyć w Incusie. Wymaga a.mu.
func (a *Agent) planACLs(cur map[string]ACL) (todo []ACL, err error) {
	names := map[string]bool{}
	for _, l := range []map[string]ACL{cur, a.state.ACLs} {
		for n := range l {
			names[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		here, exists := cur[n]
		want, shared := a.state.ACLs[n]
		mark, managed := a.acls[n]
		body := here.body()
		switch {
		case !exists && want.Deleted:
			a.acls[n] = aclMark{"", want.Updated}
		case !exists && managed && mark.Body != "":
			want.Deleted, want.Updated = true, stamp(want.Updated)
			a.state.ACLs[n] = want
			a.acls[n] = aclMark{"", want.Updated}
		case !exists:
			todo = append(todo, want)
		case managed && mark.Body == aclUnread:
			a.acls[n] = aclMark{body, mark.Version}
		case managed && body != mark.Body, !shared:
			here.Updated = stamp(want.Updated)
			a.state.ACLs[n] = here
			a.acls[n] = aclMark{body, here.Updated}
		case !want.Deleted && body == want.body():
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
	var list []ACL
	if err := incusAPI("GET", aclPath+"?recursion=1", nil, &list); err != nil {
		return err
	}
	cur := map[string]ACL{}
	for _, c := range list {
		cur[c.Name] = c
	}
	a.mu.Lock()
	todo, err := a.planACLs(cur)
	a.save()
	a.mu.Unlock()
	for _, c := range todo {
		_, exists := cur[c.Name]
		if e := applyACL(c, exists); e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", c.Name, e))
		} else if c.Deleted {
			a.acls[c.Name] = aclMark{"", c.Updated}
		} else {
			mark := aclMark{aclUnread, c.Updated}
			var now ACL // Incus może zapisać reguły w innej postaci
			if incusAPI("GET", aclPath+"/"+url.PathEscape(c.Name), nil, &now) == nil {
				mark.Body = now.body()
			}
			a.acls[c.Name] = mark
		}
	}
	if !maps.Equal(a.aclsSaved, a.acls) {
		e := writeJSON("acls.json", a.acls)
		if e == nil {
			a.aclsSaved = maps.Clone(a.acls)
		}
		err = errors.Join(err, e)
	}
	return err
}

func applyACL(c ACL, exists bool) error {
	path := aclPath + "/" + url.PathEscape(c.Name)
	if c.Deleted {
		return incusAPI("DELETE", path, nil, nil)
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(c.body()), &in); err != nil {
		return err
	}
	if exists {
		return incusAPI("PUT", path, in, nil)
	}
	in["name"] = c.Name
	return incusAPI("POST", aclPath, in, nil)
}
