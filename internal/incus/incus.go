// SPDX-License-Identifier: AGPL-3.0-or-later

// Package incus talks to the local Incus through its socket.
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

// SocketPath is a variable for tests.
var SocketPath = "/var/lib/incus/unix.socket"

var incusHTTP = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", SocketPath)
	}},
}

// Local passes requests to the local Incus. It has no overall time limit: consoles, copies and uploads last as long as they need.
var Local http.RoundTripper = &http.Transport{
	DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", SocketPath)
	},
	IdleConnTimeout: time.Minute,
}

var ErrNotFound = errors.New("not found")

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
		if op.StatusCode == 103 {
			return errors.New("incus: the operation is still running after 15 s; it may yet succeed")
		}
		if op.StatusCode != 200 {
			return fmt.Errorf("incus: operation failed: %s", op.Err)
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
		return errors.New("this Incus version does not announce instance addresses over BGP; 7.2 or newer is needed (or 7.0.1 LTS)")
	}
	return nil
}

// EnsureNetworks creates the same networks on every host. It leaves existing web UI settings alone: the default profile
// gets a network card only together with a new network, because later its absence is a decision of the user.
func EnsureNetworks(id int, dns mesh.Settings) error {
	var srv struct{ Config map[string]string }
	if err := Call("GET", "/1.0", nil, &srv); err != nil {
		return err
	}
	want := map[string]string{
		"core.bgp_address":  mesh.HostIP(id) + ":1790",
		"core.bgp_asn":      strconv.Itoa(mesh.ASN(id)),
		"core.bgp_routerid": fmt.Sprintf("169.254.2.%d", id), // different from the one in BIRD
	}
	// An address from before joining again now belongs to another host or to nobody.
	a := srv.Config["core.https_address"]
	if a == "" || strings.HasPrefix(a, "100.64.0.") && !strings.HasPrefix(a, mesh.HostIP(id)+":") {
		want["core.https_address"] = mesh.HostIP(id) + ":8443"
	}
	if d := diff(srv.Config, want); len(d) > 0 {
		if err := Call("PATCH", "/1.0", map[string]any{"config": d}, nil); err != nil {
			return err
		}
	}
	created := false
	for name, p := range mesh.Pools {
		cfg := map[string]string{
			"ipv4.address": p.Gateway, "ipv4.nat": "false", "ipv6.address": "none",
			"ipv4.dhcp.ranges": p.First.String() + "-" + p.Last.String(),
			"bridge.mtu":       strconv.Itoa(mesh.InnerMTU), "bridge.hwaddr": p.Mac,
			"bgp.ipv4.instances":     "true",
			"bgp.peers.bird.address": mesh.HostIP(id), "bgp.peers.bird.asn": strconv.Itoa(mesh.ASN(id)),
		}
		if name == mesh.NetMain && dns.Updated != 0 { // left alone until somebody sets it
			cfg["dns.nameservers"], cfg["dns.search"] = strings.Join(dns.DNS, ","), strings.Join(dns.Search, ",")
		}
		var cur struct{ Config map[string]string }
		err := Call("GET", "/1.0/networks/"+name, nil, &cur)
		switch {
		case errors.Is(err, ErrNotFound):
			err = Call("POST", "/1.0/networks", map[string]any{"name": name, "type": "bridge", "config": cfg}, nil)
			created = created || name == mesh.NetMain && err == nil
		case err == nil:
			if d := diff(cur.Config, cfg); len(d) > 0 {
				err = Call("PATCH", "/1.0/networks/"+name, map[string]any{"config": d}, nil)
			}
		}
		if err != nil {
			return fmt.Errorf("network %s: %w", name, err)
		}
	}
	if !created {
		return nil
	}
	err := addCard()
	if err != nil { // without the network the next attempt starts from the beginning
		_ = Call("DELETE", "/1.0/networks/"+mesh.NetMain, nil, nil)
	}
	return err
}

// addCard connects the default profile to the main network, unless it already has another one.
func addCard() error {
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

// HasPool reports whether there is any storage pool. Without one no instance can be created.
func HasPool() (bool, error) {
	var pools []string
	err := Call("GET", "/1.0/storage-pools", nil, &pools)
	return len(pools) > 0, err
}

// CreatePool keeps instances in a plain directory, which works on every disk.
func CreatePool() error {
	return Call("POST", "/1.0/storage-pools", map[string]any{"name": "default", "driver": "dir"}, nil)
}

// UsePool puts the disks of new instances in the pool from CreatePool.
func UsePool() error {
	return Call("PATCH", "/1.0/profiles/default", map[string]any{"devices": map[string]any{
		"root": map[string]string{"type": "disk", "path": "/", "pool": "default"}}}, nil)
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
		Ephemeral                   bool
		Config                      map[string]string            `json:"expanded_config"`
		Devices                     map[string]map[string]string `json:"expanded_devices"`
		State                       *struct {
			Network map[string]struct {
				Hwaddr    string
				Addresses []struct{ Family, Address, Scope string }
			}
		}
		Profiles []string
	}
	if err := Call("GET", "/1.0/instances?recursion=2&all-projects=true", nil, &raw); err != nil {
		return nil, err
	}
	out := []mesh.Instance{}
	for _, r := range raw {
		in := mesh.Instance{Name: r.Name, Project: r.Project, Type: r.Type, Status: r.Status, Ephemeral: r.Ephemeral}
		for dev, d := range r.Devices {
			if _, ok := mesh.Pools[d["network"]]; d["type"] != "nic" || !ok {
				continue
			}
			if d[AddressKey] == "none" { // set by the user: this NIC is to have no IPv4 address
				continue
			}
			mac := d["hwaddr"]
			if mac == "" {
				mac = r.Config["volatile."+dev+".hwaddr"]
			}
			n := mesh.Nic{Device: dev, Network: d["network"], MAC: strings.ToLower(mac), IP: d["ipv4.address"],
				Filter: d[FilterKey], VLAN: d["vlan"] != "" || d["vlan.tagged"] != ""}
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
		in.Profiles = r.Profiles
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b mesh.Instance) int { return strings.Compare(a.Project+"/"+a.Name, b.Project+"/"+b.Name) })
	return out, nil
}

const (
	AddressKey = "ipv4.address"
	FilterKey  = "security.ipv4_filtering" // the NIC can send only from its own address and MAC
)

// SetNIC stores a setting in the NIC configuration, so it travels with the instance.
func SetNIC(in mesh.Instance, dev, key, value string) error {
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
	d[key] = value
	return Call("PATCH", path, map[string]any{"devices": map[string]any{dev: d}}, nil)
}
