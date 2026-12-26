# Web panel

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
