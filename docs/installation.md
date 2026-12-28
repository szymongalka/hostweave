# Installation

## Requirements

- Debian 13 on x86_64, root access, `sudo` and `curl`
- free ports TCP 179 and 7946, UDP 51820 and 51821
- no other routes in 100.64.0.0/10 and 172.16.0.0/16 and no FRR

The installer adds the missing packages: `bird2`, `wireguard-tools`, `nftables` and Incus with its web UI from the `stable` channel of
https://github.com/zabbly/incus. An Incus that is already there stays as it is and must be 7.2 or newer.
Then the program checks the other requirements and does not join the network if something conflicts.

## First host

It must have a public address and open ports UDP 51820 (hosts) and 51821 (clients):

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh

The setup asks for the host name, its public address and your own access. Nothing changes until you accept the summary. It then:

- creates the network,
- creates a storage pool in a plain directory, if Incus has none; choose "I will add it myself" to use ZFS or Btrfs,
- creates a WireGuard profile for your device, with access to the whole network,
- creates a [certificate](access.md#certificates-for-the-incus-web-ui) for the Incus web UI,
- turns on the [web panel](panel.md), if you want it.

The files for your device are in the `hostweave-files` directory where you ran the command. At the end the setup prints
how to copy and use them, and the password of the certificate, which is not shown again. When a step after creating the network fails, the others
are still done, and the command that finishes it is printed.

If the connection breaks while the setup is working, run `sudo ./hostweave upgrade`, or the installer with `upgrade` at its end.
It finishes the installation of the host. Then create your access, if it is missing:

    sudo hostweave client add laptop --user jan
    sudo hostweave user set jan admin && sleep 10 && sudo hostweave confirm
    sudo hostweave cert add jan-laptop

Without questions, only the network:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh -s -- init --name waw --endpoint 203.0.113.5

Then on a new Incus also create a storage pool:

    sudo incus storage create default dir
    sudo incus profile device add default root disk path=/ pool=default

## Other hosts

On any host in the network, create an invite, valid for an hour:

    sudo hostweave invite

Run the printed command on the new host. It installs the same version as the inviting host. Optional arguments at its end:
`--name home` instead of the system host name, and `--endpoint IP` or `--endpoint DOMAIN` for a public host.

Repeat a failed or interrupted `join` with the same token. If the host is already in the network and only the installation
was interrupted, `sudo /opt/hostweave/bin/hostweave upgrade` finishes it.

## Hosts behind NAT

A host without `--endpoint` needs no open port and no settings on the router. It connects to the public hosts by itself,
and they tell the others at which address they see it. Two hosts behind NAT then connect directly:

- behind the same router, through their local addresses,
- behind different routers, by sending to each other at the same time, which opens the way on both sides.

When an address changes, for example after the router restarts, the hosts find each other again, usually within a minute.
Until then, and also where a direct connection is impossible, traffic goes through a third host. Some routers and mobile
networks use a different port for every destination; two hosts that are both behind such a NAT never connect directly.
Forward UDP 51820 to one of them and give it a public address with `hostweave endpoint` to change that.

If the router is a plain Linux machine, for example a Proxmox host with a `masquerade` rule, its firewall must drop packets from
the internet that nobody asked for, as home routers do. If it accepts them, it changes the port of your host and the direct
connection fails:

    iifname "eth0" udp dport 51820 ct state new drop    # nftables, in a chain with "hook input"

`hostweave status` shows for every host whether the connection is direct.

## Domain names and changing addresses

A public host can have a name instead of an address, for example from a dynamic DNS service:

    sudo hostweave endpoint home.example.com

The same works in `init` and `join` as `--endpoint home.example.com`, and with a port, `home.example.com:51820`.
The other hosts check the name every 30 seconds and keep the last known address when DNS does not answer.
All hosts must run a version that supports names; until then the command refuses.

Changing the address of a host does not interrupt anything if the host answers at the new one.
`hostweave endpoint none` turns it into a host behind NAT; the network needs at least one public host.

## Upgrade

Upgrade hosts one at a time:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh -s -- upgrade

Neighbouring versions work together, so there is no hurry between the hosts, and the network keeps working during the upgrade.
To return to the previous version, run its installer the same way, for example from
`https://github.com/szymongalka/hostweave/releases/download/26.12.5/install.sh`.
First replace domain names of hosts with addresses if that version does not support names.

While a host is moving an instance to another one, `upgrade` refuses to run on it. Try again when the move is done.

## Without the installer

Install the packages yourself, copy the program to the host and run `./hostweave` with the same arguments, or `./hostweave setup` for the guided setup.

## Removing a host

First move the instances: `remove` frees their addresses, so other instances can get them,
and takes away the access to Incus the host got when it moved instances to others.
Then on another host run `hostweave remove home`, and on the host being removed `hostweave leave`. The latter stops the services,
removes the keys, interfaces and firewall, and takes away the access to Incus on that host given through the network: to the other
hosts and to the certificates from `hostweave cert`. Clients that you added to Incus yourself stay, and so do the `net0` and `pub0`
networks, the web UI address and the program files, because Incus uses them.
After `leave` the host can return with a new invite.

## Files

Everything is in `/opt/hostweave`, and the system only has links to it. The directory must be on the root filesystem,
because the services start before other disks are mounted.

- `bin/hostweave` - the program; link `/usr/local/bin/hostweave`
- `data/` - host key, shared secret, address registry and panel settings, root-only
- `etc/bird.conf` - generated; link `/etc/bird/bird.conf`, with the previous version `bird.conf.before-hostweave` next to it
- `etc/sysctl.conf` - link `/etc/sysctl.d/99-hostweave.conf`; lets Incus start even without the Hostweave network
- `systemd/` - the `hostweave` and `hostweave-net` services; links in `/etc/systemd/system/`
