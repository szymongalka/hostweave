// SPDX-License-Identifier: AGPL-3.0-or-later

package incus

import (
	"encoding/json"
	"net/url"

	"hostweave/internal/mesh"
)

const ACLPath = "/1.0/network-acls"

func ApplyACL(c mesh.ACL, exists bool) error {
	path := ACLPath + "/" + url.PathEscape(c.Name)
	if c.Deleted {
		return Call("DELETE", path, nil, nil)
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(c.Body()), &in); err != nil {
		return err
	}
	if exists {
		return Call("PUT", path, in, nil)
	}
	in["name"] = c.Name
	return Call("POST", ACLPath, in, nil)
}
