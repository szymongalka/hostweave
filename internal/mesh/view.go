// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// View is the data for the TUI and the CLI; it contains no secrets.
type View struct {
	Self   int
	State  State
	Status map[int]Status
	Age    map[int]int // seconds since the last message
}

func (v View) ClientByName(name string) (Client, error) {
	var found []Client
	for _, c := range v.State.ClientList() {
		if c.Label() == name || c.Name == name || c.IP == name {
			found = append(found, c)
		}
	}
	switch len(found) {
	case 0:
		return Client{}, fmt.Errorf("no such client: %s", name)
	case 1:
		return found[0], nil
	}
	return Client{}, fmt.Errorf("%s belongs to several users; use USER/NAME", name)
}

// ClientState tells whether the client is connected and through which host.
func (v View) ClientState(c Client) (state, via string, seen int64) {
	for _, s := range v.Status {
		seen = max(seen, s.Clients[c.IP].Handshake)
	}
	id, _ := ClientOwner(c.IP, v.Status)
	switch {
	case c.Disabled:
		return "disabled", "", seen
	case id == 0:
		return "never", "", 0
	case v.Stale(id):
		return "unknown", v.State.Hosts[id].Name, seen
	case time.Since(time.Unix(v.Status[id].Clients[c.IP].Handshake, 0)) < ClientStale:
		return "connected", v.State.Hosts[id].Name, seen
	}
	return "disconnected", v.State.Hosts[id].Name, seen
}

// Mixed reports whether the available hosts run different versions.
func (v View) Mixed() bool {
	seen := map[string]bool{}
	for _, h := range v.State.Active() {
		if !v.Stale(h.ID) {
			seen[v.Status[h.ID].Version] = true
		}
	}
	return len(seen) > 1
}

func Ago(t int64) string {
	if t == 0 {
		return "never"
	}
	d := time.Since(time.Unix(t, 0))
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%d s ago", max(0, int(d.Seconds())))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// LockText describes the host firewall on the internet side.
func (v View) LockText(id int) string {
	_, ver := v.State.Access.At(time.Now())
	switch {
	case v.Stale(id):
		return "unknown, host not responding"
	case v.Status[id].Policy != ver:
		return "changing"
	case v.Policy().IsLocked(id):
		return "on"
	}
	return "off"
}

func (v View) RuleHost(r Rule) string {
	if r.Host == 0 {
		return "all"
	}
	return v.State.Hosts[r.Host].Name
}

// HostByName finds a host by its name or number. The name comes first, because it may consist of digits.
func (v View) HostByName(name string) (int, error) {
	hosts := v.State.Active()
	for _, h := range hosts {
		if strings.EqualFold(h.Name, name) {
			return h.ID, nil
		}
	}
	for _, h := range hosts {
		if name == strconv.Itoa(h.ID) {
			return h.ID, nil
		}
	}
	return 0, fmt.Errorf("no such host: %s", name)
}

func (v View) PathText(id int) string {
	if id == v.Self {
		return "this host"
	}
	via, ok := v.Status[v.Self].Paths[id]
	switch {
	case !ok:
		return "unreachable"
	case via == id:
		return "direct"
	default:
		return "via " + v.State.Hosts[via].Name
	}
}

func (v View) Stale(id int) bool { age, ok := v.Age[id]; return !ok || age > int(Silence.Seconds()) }

// LastSeen tells when the host last reported.
func (v View) LastSeen(id int) string {
	age, ok := v.Age[id]
	if !ok {
		return "never"
	}
	return Ago(time.Now().Unix() - int64(age))
}

// InstanceState is the state the host reports, unless it has gone silent.
func (v View) InstanceState(r Row) string {
	if v.Stale(r.Host) {
		return "unknown"
	}
	return r.In.Status
}

type Row struct {
	Host int
	In   Instance
}

func (r Row) Label() string {
	if r.In.Project != "default" {
		return r.In.Project + "/" + r.In.Name
	}
	return r.In.Name
}

func (r Row) IPs() string {
	var s []string
	for _, n := range r.In.Nics {
		if n.IP != "" {
			s = append(s, n.IP)
		}
	}
	return strings.Join(s, ", ")
}

func (r Row) Note() string {
	for _, n := range r.In.Nics {
		if n.Current != "" && n.IP != n.Current {
			return "new address after instance restart"
		}
	}
	if len(r.In.Nics) == 0 {
		return "outside the shared network"
	}
	return ""
}

func (v View) Rows() []Row {
	var out []Row
	for _, h := range v.State.Active() {
		for _, in := range v.Status[h.ID].Instances {
			out = append(out, Row{h.ID, in})
		}
	}
	slices.SortStableFunc(out, func(a, b Row) int { return strings.Compare(a.Label(), b.Label()) })
	return out
}

func (v View) Policy() Policy {
	p, _ := v.State.Access.At(time.Now())
	return p
}

// TrialLeft returns the seconds left to confirm a change; 0 = nothing is waiting.
func (v View) TrialLeft() int {
	acc := v.State.Access
	if acc.Prev == nil {
		return 0
	}
	return int(max(0, time.Until(time.Unix(0, acc.Until))).Round(time.Second).Seconds())
}

func (v View) UserNames() []string {
	names := map[string]bool{}
	for u := range v.Policy().Users {
		names[u] = true
	}
	for _, c := range v.State.ClientList() {
		names[c.User] = true
	}
	return slices.Sorted(maps.Keys(names))
}
