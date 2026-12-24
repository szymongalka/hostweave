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

// View to dane dla TUI i CLI; nie zawiera sekretów.
type View struct {
	Self   int
	State  State
	Status map[int]Status
	Age    map[int]int // sekundy od ostatniej wiadomości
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
		return Client{}, fmt.Errorf("nie ma klienta %s", name)
	case 1:
		return found[0], nil
	}
	return Client{}, fmt.Errorf("%s ma kilku użytkowników; podaj UŻYTKOWNIK/NAZWA", name)
}

// ClientState opisuje, czy i przez który host klient jest połączony.
func (v View) ClientState(c Client) (state, via string, seen int64) {
	for _, s := range v.Status {
		seen = max(seen, s.Clients[c.IP].Handshake)
	}
	id, _ := ClientOwner(c.IP, v.Status)
	switch {
	case c.Disabled:
		return "wyłączony", "", seen
	case id == 0:
		return "nigdy", "", 0
	case v.Stale(id):
		return "nieznany", v.State.Hosts[id].Name, seen
	case time.Since(time.Unix(v.Status[id].Clients[c.IP].Handshake, 0)) < ClientStale:
		return "połączony", v.State.Hosts[id].Name, seen
	}
	return "rozłączony", v.State.Hosts[id].Name, seen
}

// Mixed zwraca prawdę, gdy dostępne hosty mają różne wersje programu.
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
		return "nigdy"
	}
	d := time.Since(time.Unix(t, 0))
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%d s temu", max(0, int(d.Seconds())))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min temu", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d godz. temu", int(d.Hours()))
	}
	return fmt.Sprintf("%d dni temu", int(d.Hours()/24))
}

// LockText opisuje zaporę hosta od strony internetu.
func (v View) LockText(id int) string {
	_, ver := v.State.Access.At(time.Now())
	switch {
	case v.Stale(id):
		return "nieznana, host nie odpowiada"
	case v.Status[id].Policy != ver:
		return "w trakcie zmiany"
	case v.Policy().IsLocked(id):
		return "włączona"
	}
	return "wyłączona"
}

func (v View) RuleHost(r Rule) string {
	if r.Host == 0 {
		return "wszystkie"
	}
	return v.State.Hosts[r.Host].Name
}

func (v View) HostByName(name string) (int, error) {
	for _, h := range v.State.Active() {
		if strings.EqualFold(h.Name, name) || name == strconv.Itoa(h.ID) {
			return h.ID, nil
		}
	}
	return 0, fmt.Errorf("nie ma hosta %s", name)
}

func (v View) PathText(id int) string {
	if id == v.Self {
		return "ten host"
	}
	via, ok := v.Status[v.Self].Paths[id]
	switch {
	case !ok:
		return "brak łączności"
	case via == id:
		return "bezpośrednio"
	default:
		return "przez " + v.State.Hosts[via].Name
	}
}

func (v View) Stale(id int) bool { age, ok := v.Age[id]; return !ok || age > int(Silence.Seconds()) }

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
			return "nowy adres po restarcie instancji"
		}
	}
	if len(r.In.Nics) == 0 {
		return "poza wspólną siecią"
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

// TrialLeft zwraca, ile sekund zostało na potwierdzenie zmiany; 0 = nic nie czeka.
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
