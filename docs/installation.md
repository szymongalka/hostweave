# Installation

## Requirements

- Debian 13, root access
- Incus 7.2 or newer (the `stable` channel from https://github.com/zabbly/incus)
- packages: `bird2 wireguard-tools nftables`
- free ports TCP 179 and 7946, UDP 51820 and 51821
- no other routes in 100.64.0.0/10 and 172.16.0.0/16 and no FRR

The program checks this before installation and changes nothing if something conflicts.

## First host

It must have a public address and open ports UDP 51820 (hosts) and 51821 (clients). Copy the program to the host and run:

    ./hostweave init --name waw --endpoint 203.0.113.5

The program installs itself into `/opt/hostweave`, so afterwards you just run `hostweave`.

## Other hosts

On any host in the network, create a one-time token, valid for an hour:

    hostweave invite

On the new host (for a public one add `--endpoint IP`):

    ./hostweave join TOKEN --name home

Repeat a failed or interrupted `join` with the same token. If the host is already in the network and only the installation
was interrupted, `./hostweave upgrade` finishes it.

## Upgrade

Copy the new binary to the host and run `./hostweave upgrade`. Upgrade hosts one at a time.

## Removing a host

First move the instances: `remove` frees their addresses, so other instances can get them.
Then on another host run `hostweave remove home`, and on the host being removed `hostweave leave`. The latter stops the services
and removes the keys, interfaces and firewall. The `net0` and `pub0` networks, the web UI address and the program files
stay, because Incus uses them.
After `leave` the host can return with a new invite.

## Files

Everything is in `/opt/hostweave`, and the system only has links to it. The directory must be on the root filesystem,
because the services start before other disks are mounted.

- `bin/hostweave` - the program; link `/usr/local/bin/hostweave`
- `data/` - host key, shared secret, address registry and panel settings, root-only
- `etc/bird.conf` - generated; link `/etc/bird/bird.conf`, with the previous version `bird.conf.before-hostweave` next to it
- `etc/sysctl.conf` - link `/etc/sysctl.d/99-hostweave.conf`; lets Incus start even without the Hostweave network
- `systemd/` - the `hostweave` and `hostweave-net` services; links in `/etc/systemd/system/`
