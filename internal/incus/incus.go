// SPDX-License-Identifier: AGPL-3.0-or-later

// Package incus rozmawia z lokalnym Incusem przez jego gniazdo.
package incus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"hostweave/internal/mesh"
)

var incusHTTP = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/var/lib/incus/unix.socket")
	}},
}

var ErrNotFound = errors.New("nie znaleziono")

func Call(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://incus"+path, body)
	if err != nil {
		return err
	}
	resp, err := incusHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("incus: %w", err)
	}
	defer resp.Body.Close()
	var r struct {
		Type, Error, Operation string
		ErrorCode              int `json:"error_code"`
		Metadata               json.RawMessage
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return fmt.Errorf("incus: %w", err)
	}
	if r.Type == "error" {
		if r.ErrorCode == 404 {
			return ErrNotFound
		}
		return fmt.Errorf("incus: %s", r.Error)
	}
	if r.Type == "async" {
		var op struct {
			StatusCode int `json:"status_code"`
			Err        string
		}
		if err := Call("GET", r.Operation+"/wait?timeout=15", nil, &op); err != nil {
			return err
		}
		if op.StatusCode != 200 {
			return fmt.Errorf("incus: operacja nie powiodła się: %s", op.Err)
		}
		return nil
	}
	if out != nil {
		return json.Unmarshal(r.Metadata, out)
	}
	return nil
}

func Supported() error {
	var s struct {
		Ext []string `json:"api_extensions"`
	}
	if err := Call("GET", "/1.0", nil, &s); err != nil {
		return err
	}
	if !slices.Contains(s.Ext, "network_bridge_bgp_instances") {
		return errors.New("ta wersja Incusa nie ogłasza adresów instancji po BGP; potrzebna 7.2 lub nowsza (albo 7.0.1 LTS)")
	}
	return nil
}

// EnsureNetworks zakłada te same sieci na każdym hoście. Istniejących ustawień webui nie zmienia.
func EnsureNetworks(id int, dns mesh.Settings) error {
	var srv struct{ Config map[string]string }
	if err := Call("GET", "/1.0", nil, &srv); err != nil {
		return err
	}
	want := map[string]string{
		"core.bgp_address":  mesh.HostIP(id) + ":1790",
		"core.bgp_asn":      strconv.Itoa(mesh.ASN(id)),
		"core.bgp_routerid": fmt.Sprintf("169.254.2.%d", id), // inny niż w BIRD
	}
	// Adres sprzed ponownego dołączenia należy już do innego hosta albo do nikogo.
	a := srv.Config["core.https_address"]
	if a == "" || strings.HasPrefix(a, "100.64.0.") && !strings.HasPrefix(a, mesh.HostIP(id)+":") {
		want["core.https_address"] = mesh.HostIP(id) + ":8443"
	}
	if d := diff(srv.Config, want); len(d) > 0 {
		if err := Call("PATCH", "/1.0", map[string]any{"config": d}, nil); err != nil {
			return err
		}
	}
	for name, p := range mesh.Pools {
		cfg := map[string]string{
			"ipv4.address": p.Gateway, "ipv4.nat": "false", "ipv6.address": "none",
			"ipv4.dhcp.ranges": p.First.String() + "-" + p.Last.String(),
			"bridge.mtu":       strconv.Itoa(mesh.InnerMTU), "bridge.hwaddr": p.Mac,
			"bgp.ipv4.instances":     "true",
			"bgp.peers.bird.address": mesh.HostIP(id), "bgp.peers.bird.asn": strconv.Itoa(mesh.ASN(id)),
		}
		if name == mesh.NetMain && dns.Updated != 0 { // dopóki nikt tego nie ustawił, nie ruszamy
			cfg["dns.nameservers"], cfg["dns.search"] = strings.Join(dns.DNS, ","), strings.Join(dns.Search, ",")
		}
		var cur struct{ Config map[string]string }
		err := Call("GET", "/1.0/networks/"+name, nil, &cur)
		switch {
		case errors.Is(err, ErrNotFound):
			err = Call("POST", "/1.0/networks", map[string]any{"name": name, "type": "bridge", "config": cfg}, nil)
		case err == nil:
			if d := diff(cur.Config, cfg); len(d) > 0 {
				err = Call("PATCH", "/1.0/networks/"+name, map[string]any{"config": d}, nil)
			}
		}
		if err != nil {
			return fmt.Errorf("sieć %s: %w", name, err)
		}
	}
	var prof struct {
		Devices map[string]map[string]string
	}
	if err := Call("GET", "/1.0/profiles/default", nil, &prof); err != nil {
		return err
	}
	for _, d := range prof.Devices {
		if d["type"] == "nic" {
			return nil
		}
	}
	return Call("PATCH", "/1.0/profiles/default", map[string]any{"devices": map[string]any{
		"eth0": map[string]string{"type": "nic", "network": mesh.NetMain, "name": "eth0"}}}, nil)
}

func diff(cur, want map[string]string) map[string]string {
	d := map[string]string{}
	for k, v := range want {
		if cur[k] != v {
			d[k] = v
		}
	}
	return d
}

func Instances() ([]mesh.Instance, error) {
	var raw []struct {
		Name, Project, Type, Status string
		Config                      map[string]string            `json:"expanded_config"`
		Devices                     map[string]map[string]string `json:"expanded_devices"`
		State                       *struct {
			Network map[string]struct {
				Hwaddr    string
				Addresses []struct{ Family, Address, Scope string }
			}
		}
	}
	if err := Call("GET", "/1.0/instances?recursion=2&all-projects=true", nil, &raw); err != nil {
		return nil, err
	}
	out := []mesh.Instance{}
	for _, r := range raw {
		in := mesh.Instance{Name: r.Name, Project: r.Project, Type: r.Type, Status: r.Status}
		for dev, d := range r.Devices {
			if _, ok := mesh.Pools[d["network"]]; d["type"] != "nic" || !ok {
				continue
			}
			mac := d["hwaddr"]
			if mac == "" {
				mac = r.Config["volatile."+dev+".hwaddr"]
			}
			n := mesh.Nic{Device: dev, Network: d["network"], MAC: strings.ToLower(mac), IP: d["ipv4.address"]}
			if r.State != nil {
				for _, i := range r.State.Network {
					for _, a := range i.Addresses {
						if n.MAC != "" && strings.EqualFold(i.Hwaddr, n.MAC) && n.Current == "" && mesh.PoolOf(a.Address) == n.Network {
							n.Current = a.Address
						}
					}
				}
			}
			in.Nics = append(in.Nics, n)
		}
		slices.SortFunc(in.Nics, func(a, b mesh.Nic) int { return strings.Compare(a.Device, b.Device) })
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b mesh.Instance) int { return strings.Compare(a.Project+"/"+a.Name, b.Project+"/"+b.Name) })
	return out, nil
}

// PinIP zapisuje adres w konfiguracji karty, dzięki czemu wędruje on razem z instancją.
func PinIP(in mesh.Instance, dev, ip string) error {
	path := "/1.0/instances/" + url.PathEscape(in.Name) + "?project=" + url.QueryEscape(in.Project)
	var cur struct {
		Expanded map[string]map[string]string `json:"expanded_devices"`
	}
	if err := Call("GET", path, nil, &cur); err != nil {
		return err
	}
	d := cur.Expanded[dev]
	if d == nil {
		return ErrNotFound
	}
	d["ipv4.address"] = ip
	return Call("PATCH", path, map[string]any{"devices": map[string]any{dev: d}}, nil)
}
