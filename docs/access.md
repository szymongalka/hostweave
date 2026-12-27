# Access and firewall

## WireGuard clients

    hostweave client add laptop --user anna
    hostweave client add phone --user anna --phone --qr

Profiles are written to the `user/device` directory, one file per host. With `--qr` the program shows codes to scan
instead of writing files.
A client has one fixed address and a separate profile for every public host (UDP 51821).
Enable one profile at a time; the route moves to the host the client connected to last.
The private key exists only in the profile. If you lose it, run `hostweave client rekey anna/laptop`.

Internal (100.96.0.0/12) and external addresses (`--external`, 100.112.0.0/12) only help to organize devices.
What a client can reach is decided by groups alone.

Profiles are created for public hosts that are in the network when the key is issued. After adding a public
host, issue them again with `rekey`. After a host changes its address, correct the `Endpoint` line in existing profiles.
A host with a [domain name](installation.md#domain-names-and-changing-addresses) has the name there, so it is enough to turn the profile off and on.

`hostweave dns SERVERS --search DOMAINS` sets DNS in new profiles and in the `net0` network.
`hostweave dns off` clears both, and `hostweave dns --search off` only the domains.
These servers are reachable on port 53 by every client, even one without a group.

## Access groups

    hostweave group set www 100.80.0.5:443 hosts:22
    hostweave user set anna www
    hostweave user set jan admin
    hostweave confirm

A group is a list of targets, optionally with a port: `all`, `hosts`, `instances`, `isolated`, `clients`, an address or a network.
Groups are assigned to a user and cover all of the user's devices. Without a group nothing but the DNS server is reachable.
The built-in `admin` group covers the whole network. Groups say where a device may connect;
they do not restrict connections from instances to a device.

## Certificates for the Incus web UI

    hostweave cert add jan-laptop
    hostweave cert add ci --file ci.crt
    hostweave cert
    hostweave cert remove jan-laptop

A certificate is added once and Incus accepts it on every host, also on those that join later. The first command creates a key
and writes it with the certificate to `jan-laptop.p12`. Import the file into the browser with the printed password and open
`https://100.64.0.N:8443`. The key exists only in that file. The certificate is valid for 2 years.
`--file` adds a certificate you already have, for example from `incus remote generate-certificate`.
The same is in the TUI and in the web panel, where the key is created in the browser.

- A certificate gives full control over Incus on every host, and so over the hosts. It also opens the web panel, where it is on.
- `hostweave cert` shows the hosts that have not applied a change yet. A host that is offline accepts a removed certificate until it is back.
- A removed certificate cannot be added again; create a new one.
- The agent restores a certificate removed directly in Incus, so remove it with Hostweave.
  It does not touch certificates added directly in Incus.
- The web UI is reachable only from the network, so the device also needs a WireGuard client with a group such as `hosts:8443`.

## Host firewall

    hostweave firewall
    hostweave firewall on waw
    hostweave firewall open 443 --host all
    hostweave firewall close 1
    hostweave confirm

- When on, the firewall closes everything from the internet except WireGuard and ICMP. It is off on a new host,
  so that the installation does not cut off SSH.
- Rules only open ports, so their order does not matter. `--from` narrows them to a network, e.g. `203.0.113.0/24`.
- A host behind NAT with the firewall on still accepts SSH from private IPv4 networks.
- It closes the interfaces used by the default IPv4 or IPv6 route, including ports forwarded to containers.
  Other interfaces stay open. At system startup the firewall comes up after the network.
- Other firewalls on the host work independently.

## Reverting changes

A firewall, port, group or user change runs as a trial for 2 minutes. Without `hostweave confirm` every host
returns to the last confirmed configuration by itself, even when cut off from the rest of the network.
Further changes made during the trial revert together. You can confirm once every available host has applied the change.
Hosts need synchronized clocks (NTP): if they differ by more than 2 minutes, a change may revert at once.

Disabling and removing a client and changing a host address take effect at once and do not revert on their own.
When two disconnected parts of the network change access independently, the newer configuration applies once they reconnect.

## Traffic between instances

Control it with ACLs in the Incus web UI. When an ACL in the `default` project is created, changed or deleted on one host,
the agent does the same on the others, so an instance keeps its rules after a move.

- An instance can send only from its own address, so rules can rely on addresses. The agent sets `security.ipv4_filtering=true`
  on NICs in `net0` and `pub0` that do not have this option, except NICs with a VLAN. An instance that needs more addresses,
  such as a router or one with a floating address, gets `false`, which the agent leaves alone:

      incus config device set vpn eth0 security.ipv4_filtering=false

  If `eth0` still comes only from a profile, use `override` instead of `set`.
  A running instance that does not use its assigned address yet gets the filter only when it does, at the latest after its restart.
- Use addresses in rules. Incus does not support names of other ACLs on bridge networks.
- Projects with `features.networks=false` use the shared networks and ACLs. Hostweave does not connect a project's own networks.
- Incus refuses to delete an ACL that an instance uses. The host then shows an error and tries again.
- If a joining host already has an ACL of the same name and different content, the agent does not change it and reports a conflict.
