# Web panel

![Instances of all hosts in the panel](images/instances.png)

The panel is off by default. Turn it on separately on every host where it should run:

    hostweave cert add jan-laptop
    hostweave web on

It runs at `https://100.64.0.N:7443`, only on the host's internal address. VPN clients get access through groups,
for example `hosts:7443`; instances in `net0` can see the login page. The browser will warn about a self-signed certificate:
compare its fingerprint with the one `hostweave web` shows.

A logged-in user has full control over the network, so the panel is for a single administrator.
Whoever gets in, also through OIDC, can create a certificate for Incus, which means root on every host and access that
outlasts the session. There are two ways to log in:

- With a client certificate in the browser, accepted by its SHA-256 fingerprint. Every
  [certificate for the Incus web UI](access.md#certificates-for-the-incus-web-ui) works. `hostweave web cert FILE.crt` adds one
  that Incus does not accept and that opens only the panel of this host.
  It works only when connecting straight to the panel, without a proxy.
- Through OIDC. At the issuer set the redirect URI to `https://panel.example.com/auth/callback`:

      hostweave web oidc --issuer https://sso.example.com --client-id hostweave --user anna@example.com \
        --url https://panel.example.com --secret-file secret.txt

  `--user` is the `sub` or an email address that the issuer marks as verified in the ID token. `--url` is the panel address
  in the browser: the proxy, or directly `https://100.64.0.N:7443`. The secret is optional; `--secret-file -` reads it
  from standard input.

An OIDC session lasts 8 hours. It also ends when the agent restarts or the panel settings change.
Remove a certificate of this panel with `hostweave web cert remove FINGERPRINT`, one of the whole network with `hostweave cert remove NAME`, and OIDC with `hostweave web oidc off`.

## Remote Incus

`https://100.64.0.N:7443/ui/` (**Remote Incus** in the menu of the panel) opens the Incus web UI with the instances of all hosts, under the same login as the panel.
The hosts look like members of a cluster there, but they stay independent: there is no quorum or common database,
and each host works when the others are down. The panel on any host shows the same.

It is the web UI installed on that host, `incus-ui-canonical`, without any changes, so it is updated with `apt`.
Hostweave answers its requests the way a cluster would. All hosts need a version of Hostweave that has this feature.

- **Instances.** You choose the host when creating one; otherwise it goes to the host with the fewest instances.
  Names are unique in the whole network. If two hosts already have the same name, rename one of them
  in the web UI of its host (port 8443).
- **Moving** to another cluster member works like `hostweave move`: a running instance is stopped, copied and started,
  also a virtual machine. Change its pool or project separately.
- **Profiles, projects, networks, pools and ACLs** change on all hosts at once. Only what you edited is sent,
  so settings that differ between hosts stay different.
- **A host that is offline catches up.** The change is made on the others at once and recorded for the silent one
  in the state that all hosts keep. After coming back it makes the missed changes on its own copy, field by field;
  the newest value from *Remote Incus* wins, also over an edit made on that host itself in the meantime.
  The host list shows how many definitions wait. If Incus refuses a change, for example removing a network
  still used there, the host reports it as an error and keeps trying. Only names and certificates
  added in the Incus web UI need all hosts online; [`hostweave cert`](access.md#certificates-for-the-incus-web-ui) does not.
  A profile, project or ACL missing on a host, for example one that has just joined, is added there when you edit and save it.
- **Images and volumes** stay on their hosts. Volumes cannot be moved or copied to another host.
- **A silent host** is shown as offline, and its instances with the status Error.
- **Evacuation, cluster groups and adding members** end with an error. Manage hosts with `hostweave`.

The web UI of a single host at port 8443 works as before, also when the panel is off.
