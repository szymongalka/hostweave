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
`--name home` instead of the system host name, and `--endpoint IP` for a public host.

Repeat a failed or interrupted `join` with the same token. If the host is already in the network and only the installation
was interrupted, `sudo /opt/hostweave/bin/hostweave upgrade` finishes it.

## Upgrade

Upgrade hosts one at a time:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh -s -- upgrade

While a host is moving an instance to another one, `upgrade` refuses to run on it. Try again when the move is done.

## Without the installer

Install the packages yourself, copy the program to the host and run `./hostweave` with the same arguments, or `./hostweave setup` for the guided setup.

## Removing a host

First move the instances: `remove` frees their addresses, so other instances can get them,
and takes away the access to Incus the host got when it moved instances to others.
Then on another host run `hostweave remove home`, and on the host being removed `hostweave leave`. The latter stops the services
and removes the keys, interfaces and firewall. Certificates for the Incus web UI stay in Incus on that host; remove them there with `incus config trust remove`. The `net0` and `pub0` networks, the web UI address and the program files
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
