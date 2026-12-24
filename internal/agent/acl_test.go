// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"testing"

	"hostweave/internal/mesh"
)

func testACL(port string) mesh.ACL {
	return mesh.ACL{Name: "www", Ingress: []map[string]string{{"action": "allow", "destination_port": port}}}
}

func TestACLSync(t *testing.T) {
	a := testAgent(t)
	plan := func(cur ...mesh.ACL) ([]mesh.ACL, error) {
		m := map[string]mesh.ACL{}
		for _, c := range cur {
			m[c.Name] = c
		}
		return a.planACLs(m)
	}
	quiet := func(what string, cur ...mesh.ACL) {
		t.Helper()
		before := a.state.ACLs["www"].Updated
		if todo, err := plan(cur...); len(todo) > 0 || err != nil || a.state.ACLs["www"].Updated != before {
			t.Fatal(what, todo, err)
		}
	}
	_, _ = plan(testACL("80"))
	first := a.state.ACLs["www"]
	if first.Updated == 0 {
		t.Fatal("a new ACL did not reach the network")
	}
	quiet("bez zmian", testACL("80"))

	_, _ = plan(testACL("443"))
	if c := a.state.ACLs["www"]; c.Updated <= first.Updated || c.Ingress[0]["destination_port"] != "443" {
		t.Fatal("edit missed", c)
	}

	remote := testACL("8080")
	remote.Updated = mesh.Stamp(a.state.ACLs["www"].Updated)
	a.state.ACLs["www"] = remote
	todo, _ := plan(testACL("443")) // the host came back with old, unedited content
	if len(todo) != 1 || a.state.ACLs["www"].Updated != remote.Updated {
		t.Fatal("old content won over the network", todo)
	}
	a.acls["www"] = aclMark{testACL("8080-8080").Body(), remote.Updated}
	quiet("Incus stored the rule differently", testACL("8080-8080"))

	_, _ = plan()
	if !a.state.ACLs["www"].Deleted {
		t.Fatal("deletion missed")
	}
	quiet("deleted")
}

func TestACLRemovedElsewhere(t *testing.T) {
	a := testAgent(t)
	_, _ = a.planACLs(map[string]mesh.ACL{"www": testACL("80")})
	c := a.state.ACLs["www"]
	c.Deleted, c.Updated = true, mesh.Stamp(c.Updated)
	a.state.ACLs["www"] = c
	for range 2 { // Incus refuses while the ACL is in use
		todo, _ := a.planACLs(map[string]mesh.ACL{"www": testACL("80")})
		if len(todo) != 1 || !todo[0].Deleted || !a.state.ACLs["www"].Deleted {
			t.Fatal("deletion lost", todo)
		}
	}
}

func TestACLConflictOnJoin(t *testing.T) {
	a := testAgent(t)
	shared := testACL("80")
	shared.Updated = 5
	a.state.ACLs["www"] = shared
	if todo, err := a.planACLs(map[string]mesh.ACL{"www": testACL("22")}); err == nil || len(todo) > 0 || a.state.ACLs["www"].Updated != 5 {
		t.Fatal("the conflict should be reported", todo, err)
	}
	if _, err := a.planACLs(map[string]mesh.ACL{"www": testACL("80")}); err != nil || a.acls["www"].Version != 5 {
		t.Fatal("matching content is still a conflict", err)
	}
	if todo, _ := a.planACLs(nil); len(todo) > 0 || !a.state.ACLs["www"].Deleted {
		t.Fatal("deletion missed", todo)
	}
}

func TestACLDeletionBeatsConflict(t *testing.T) {
	a := testAgent(t)
	gone := testACL("80")
	gone.Deleted, gone.Updated = true, 5
	a.state.ACLs["www"] = gone
	own := map[string]mesh.ACL{"www": testACL("22")}
	if todo, err := a.planACLs(own); err == nil || len(todo) > 0 || !a.state.ACLs["www"].Deleted {
		t.Fatal("rejected content returned to the network", todo, err)
	}
	_, _ = a.planACLs(nil)
	if _, err := a.planACLs(own); err != nil || a.state.ACLs["www"].Deleted {
		t.Fatal("an ACL created again after deletion should reach the network", err)
	}
}

func TestACLUnread(t *testing.T) {
	a := testAgent(t)
	c := testACL("80")
	c.Updated = 5
	a.state.ACLs["www"], a.acls["www"] = c, aclMark{aclUnread, 5}
	if todo, err := a.planACLs(map[string]mesh.ACL{"www": testACL("80-80")}); err != nil || len(todo) > 0 || a.state.ACLs["www"].Updated != 5 {
		t.Fatal("own write taken for an edit", todo, err)
	}
}
