// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"encoding/json"
	"maps"
)

// ACL to reguły sieciowe Incusa. Edytuje się je w webui dowolnego hosta, a agenci powielają zmianę.
type ACL struct {
	Name, Description string
	Config            map[string]string
	Ingress, Egress   []map[string]string
	Updated           int64
	Deleted           bool
}

func (c ACL) Body() string {
	list := func(l []map[string]string) []map[string]string { return append([]map[string]string{}, l...) }
	cfg := map[string]string{}
	maps.Copy(cfg, c.Config)
	b, _ := json.Marshal(map[string]any{"description": c.Description, "config": cfg, "ingress": list(c.Ingress), "egress": list(c.Egress)})
	return string(b)
}
