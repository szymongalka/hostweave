// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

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

// aclMark is the content found in Incus after a version was applied; empty means it was deleted.
// Any other content is an edit by the user.
type aclMark struct {
	Body    string
	Version int64
}

const aclsFile = "acls.json"

const aclUnread = "?" // applied, but the content could not be read back yet

// planACLs records user edits in the state and returns the entries to apply in Incus.
func (k *Keeper) planACLs(cur map[string]mesh.ACL) (todo []mesh.ACL, err error) {
	k.Lock()
	defer k.Unlock()
	defer k.Save()
	names := map[string]bool{}
	for _, l := range []map[string]mesh.ACL{cur, k.State.ACLs} {
		for n := range l {
			names[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		here, exists := cur[n]
		want, shared := k.State.ACLs[n]
		mark, managed := k.acls[n]
		body := here.Body()
		switch {
		case !exists && want.Deleted:
			k.acls[n] = aclMark{"", want.Updated}
		case !exists && managed && mark.Body != "":
			want.Deleted, want.Updated = true, mesh.Stamp(want.Updated)
			k.State.ACLs[n] = want
			k.acls[n] = aclMark{"", want.Updated}
		case !exists:
			todo = append(todo, want)
		case managed && mark.Body == aclUnread:
			k.acls[n] = aclMark{body, mark.Version}
		case managed && body != mark.Body, !shared:
			here.Updated = mesh.Stamp(want.Updated)
			k.State.ACLs[n] = here
			k.acls[n] = aclMark{body, here.Updated}
		case !want.Deleted && body == want.Body():
			k.acls[n] = aclMark{body, want.Updated}
		case !managed:
			err = errors.Join(err, fmt.Errorf("%s differs here from the one in the network; rename it or make the content the same", n))
		case mark.Version != want.Updated:
			todo = append(todo, want)
		}
	}
	return todo, err
}

func (k *Keeper) syncACLs() error {
	var list []mesh.ACL
	if err := incus.Call("GET", incus.ACLPath+"?recursion=1", nil, &list); err != nil {
		return err
	}
	cur := map[string]mesh.ACL{}
	for _, c := range list {
		cur[c.Name] = c
	}
	todo, err := k.planACLs(cur)
	for _, c := range todo {
		_, exists := cur[c.Name]
		if e := incus.ApplyACL(c, exists); e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", c.Name, e))
		} else if c.Deleted {
			k.acls[c.Name] = aclMark{"", c.Updated}
		} else {
			mark := aclMark{aclUnread, c.Updated}
			var now mesh.ACL // Incus may store the rules in another form
			if incus.Call("GET", incus.ACLPath+"/"+url.PathEscape(c.Name), nil, &now) == nil {
				mark.Body = now.Body()
			}
			k.acls[c.Name] = mark
		}
	}
	if !maps.Equal(k.aclsSaved, k.acls) {
		e := system.WriteJSON(aclsFile, k.acls)
		if e == nil {
			k.aclsSaved = maps.Clone(k.acls)
		}
		err = errors.Join(err, e)
	}
	return err
}
