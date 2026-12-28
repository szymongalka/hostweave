// SPDX-License-Identifier: AGPL-3.0-or-later

import { applyTheme, Button, Card, Input, loadTheme, MainTable, Modal, Notification, Select, useToastNotification } from "@canonical/react-components";
import QRCode from "qrcode";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import type { Client, ClientReq, Host, Job } from "./api";
import { Wall } from "./firewall";
import { message, t } from "./i18n";
import { Icon } from "./Icon";
import { ago, byNumbers, clientConfig, clientLabel, clientList, clientState, clientType, hostIP, instanceJobs, instanceRows, labelHelp, newKeys, path, profileName, type Row, save, splitList, stale, userGroups, webui } from "./model";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const statusText: Record<string, string> = { Running: t("Running"), Stopped: t("Stopped"), Frozen: t("Frozen"), Error: t("Error") };
const typeText: Record<string, string> = { container: t("Container"), "virtual-machine": t("VM") };

const hostKind = (h: Host) => (h.Endpoint ? t("public") : t("behind NAT"));
const Online = ({ host }: { host: Host }) => (stale(useStore().view, host.ID) ? <State kind="bad">{t("Offline")}</State> : <State kind="ok">{t("Online")}</State>);
const Webui = ({ host }: { host: number }) => (
  <a href={webui(host)} target="_blank" rel="noreferrer">
    {t("Open Incus web UI")}
  </a>
);

export const Dashboard = () => {
  const { view, hosts, now, hostName } = useStore();
  const online = hosts.filter((h) => !stale(view, h.ID));
  const relayed = online.flatMap((a) => online.filter((b) => a.ID < b.ID && path(view, a.ID, b.ID) !== "direct").map((b) => `${a.Name} ↔ ${b.Name}: ${message(path(view, a.ID, b.ID))}`));
  const errors = hosts.flatMap((h) => (view.Status[h.ID]?.Errors ?? []).map((text) => ({ host: h.Name, text })));
  const jobs = hosts.flatMap((h) => (view.Status[h.ID]?.Jobs ?? []).map((job) => ({ host: h.ID, job }))).sort((a, b) => b.job.Started - a.job.Started);
  const jobState = (host: number, j: Job) => (j.Error ? <State kind="bad">{t("Error")}</State> : j.Done ? <State kind="ok">{t("Done")}</State> : stale(view, host) ? <State kind="warn">{t("Unknown")}</State> : <State kind="warn">{t("In progress")}</State>);
  const numbers: [string, number][] = [
    [t("Hosts online"), online.length],
    [t("Running instances"), instanceRows(view).filter((i) => i.Status === "Running" && !stale(view, i.host)).length],
    [t("Connected clients"), clientList(view).filter((c) => clientState(view, c, now).state === "connected").length],
  ];
  return (
    <Page title={t("Dashboard")}>
      <div className="cards">
        <div className="stack">
          <Card title={t("Network")}>
            <dl className="numbers">
              {numbers.map(([k, v]) => (
                <div key={k}>
                  <dt>{k}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
          </Card>
          <Card title={t("Connections between hosts")}>
            <MainTable
              responsive
              headers={head("Host", "Kind", "Address", "State")}
              rows={hosts.map((h) => ({ key: h.ID, columns: [{ content: h.Name }, { content: hostKind(h) }, { content: hostIP(h.ID), className: "mono" }, { content: <Online host={h} /> }] }))}
            />
            {relayed.length > 0 && (
              <Notification severity="information" title={t("No direct connection")} className="u-no-margin--bottom">
                {relayed.join(", ")}.
              </Notification>
            )}
          </Card>
        </div>
        <Card title={t("Errors and moves")}>
          {errors.map((e) => (
            <Notification key={`${e.host} ${e.text}`} severity="negative" title={e.host} className="wrap">
              {message(e.text)}
            </Notification>
          ))}
          {jobs.map(({ host, job }) => (
            <div key={job.ID}>
              <p className="u-no-margin--bottom wrap">{message(job.Text)}</p>
              <p className="u-text--muted p-text--small">
                {jobState(host, job)}, {ago(job.Started, now)}, {t("from host %s", hostName(host))}
              </p>
            </div>
          ))}
          {!errors.length && !jobs.length && <p className="u-text--muted">{t("No errors or jobs in the last hour.")}</p>}
        </Card>
      </div>
    </Page>
  );
};

export const Instances = () => {
  const { view, hosts, hostName, move, busy } = useStore();
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<Row>();
  const [target, setTarget] = useState("");
  const [sentTo, setSentTo] = useState(0);
  const instances = instanceRows(view);
  // After a move the panel shows the same instance on the new host.
  const picked = selected && (instances.find((i) => i.key === selected.key) ?? instances.find((i) => i.host === sentTo && i.Name === selected.Name && i.Project === selected.Project));
  const job = picked && instanceJobs(view, picked).at(-1);
  const moving = !!job && !job.Done;
  const select = (i?: Row) => {
    setSelected(i);
    setSentTo(0);
    setTarget("");
  };
  const ips = (i: Row) => (i.Nics ?? []).map((n) => n.IP).filter(Boolean).join(", ") || "—";
  const networks = (i: Row) => [...new Set((i.Nics ?? []).map((n) => n.Network))].join(", ") || t("outside the shared network");
  const status = (i: Row) => {
    if (stale(view, i.host)) return <State kind="warn">{t("Unknown")}</State>;
    if (instanceJobs(view, i).some((j) => !j.Done)) return <State kind="warn">{t("Moving")}</State>;
    return <State kind={i.Status === "Running" ? "ok" : i.Status === "Error" ? "bad" : "off"}>{statusText[i.Status] ?? i.Status}</State>;
  };
  const label = (i: Row) => (i.Project === "default" ? i.Name : `${i.Project}/${i.Name}`);
  const type = (i: Row) => typeText[i.Type] ?? i.Type;
  return (
    <>
      <Page title={t("Instances")} search={setQuery}>
        <MainTable
          responsive
          sortable
          headers={head("Name", "Type", "Address", "Network", "Host", "State")}
          rows={instances
            .filter((i) => `${i.Name} ${i.Project} ${ips(i)} ${hostName(i.host)}`.toLowerCase().includes(query.trim().toLowerCase()))
            .map((i) => row(i.key, i.key === picked?.key, () => select(i), { Name: [label(i), label(i)], Type: [type(i), type(i)], Address: [<span className="mono">{ips(i)}</span>, byNumbers(ips(i))], Network: [networks(i), networks(i)], Host: [hostName(i.host), hostName(i.host)], State: [status(i), i.Status] }))}
          emptyStateMsg={t("No matching instances")}
        />
      </Page>
      {picked && (
        <Aside title={picked.Name} close={() => select()}>
          <Details rows={[[t("State"), status(picked)], [t("Type"), type(picked)], [t("Project"), picked.Project], [t("Host"), hostName(picked.host)], [t("Address"), <span className="mono">{ips(picked)}</span>], [t("Network"), networks(picked)]]} />
          {picked.Nics?.some((n) => n.Current && n.Current !== n.IP) && <Notification severity="caution">{t("The instance will use the new address after a restart.")}</Notification>}
          <h2 className="p-heading--5">{t("Move to another host")}</h2>
          {job && (moving || job.Error) && (
            <Notification severity={job.Error ? "negative" : "information"} className="wrap">
              {message(job.Text)}
            </Notification>
          )}
          <Select
            label={t("Target host")}
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            options={[{ label: t("Select a host"), value: "", disabled: true }, ...hosts.filter((h) => h.ID !== picked.host).map((h) => ({ label: h.Name, value: h.ID }))]}
            help={picked.Status === "Running" ? t("The address stays the same. The instance will be stopped during the move.") : t("The address stays the same.")}
          />
          <Button
            appearance="positive"
            disabled={!target || moving || busy}
            onClick={() => {
              void move({ Name: picked.Name, Project: picked.Project, From: picked.host, To: +target }, t("Started moving %s to %s", picked.Name, hostName(+target)));
              setSelected(picked); // after an earlier move it is on another host than when it was selected
              setSentTo(+target);
              setTarget("");
            }}
          >
            {moving ? t("Moving…") : t("Move")}
          </Button>
          <h2 className="p-heading--5">{t("Other settings")}</h2>
          <p>
            {t("Creation, console and configuration are in the Incus web UI on host %s.", hostName(picked.host))} <Webui host={picked.host} />
          </p>
        </Aside>
      )}
    </>
  );
};

const noPublicHost = t("No host has a public address, so a client would have nothing to connect to.");

type Issue = (req: ClientReq, done: string) => Promise<void>;

const NewClient = ({ close, issue }: { close: () => void; issue: Issue }) => {
  const { policy, busy } = useStore();
  const [user, setUser] = useState("");
  const [name, setName] = useState("");
  const [type, setType] = useState("internal");
  const [keepalive, setKeepalive] = useState("5");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void issue({ Action: "add", User: user, Name: name, External: type === "external", Keepalive: +keepalive }, t("Added client %s/%s", user, name));
  };
  return (
    <Aside title={t("New client")} close={close}>
      <form onSubmit={submit}>
        <Input label={t("User")} type="text" required value={user} onChange={(e) => setUser(e.target.value)} help={user && !userGroups(policy, user).length ? t("User %s has no groups, so the device will have no access. Assign them on the Access page.", user) : t("Owner of the device. Access depends on their groups.")} />
        <Input label={t("Name")} type="text" required value={name} onChange={(e) => setName(e.target.value)} help={labelHelp} />
        <Select label={t("Type")} value={type} onChange={(e) => setType(e.target.value)} help={t("Decides only the address pool, not the access.")} options={[{ label: t("Internal"), value: "internal" }, { label: t("External"), value: "external" }]} />
        <Select label={t("Device")} value={keepalive} onChange={(e) => setKeepalive(e.target.value)} options={[{ label: t("Computer (keepalive 5 s)"), value: "5" }, { label: t("Phone (keepalive 25 s, saves battery)"), value: "25" }]} />
        <Button type="submit" appearance="positive" disabled={busy}>
          {t("Create client")}
        </Button>
      </form>
    </Aside>
  );
};

const Config = ({ client, privateKey, close }: { client: Client; privateKey: string; close: () => void }) => {
  const { view, hosts } = useStore();
  const [id, setId] = useState(0);
  const [qr, setQr] = useState("");
  const locations = hosts.filter((h) => h.Endpoint);
  const host = locations.find((h) => h.ID === id) ?? locations.at(0);
  const text = host ? clientConfig(client, host, view.State.Settings, privateKey) : "";
  useEffect(() => {
    let current = true;
    setQr("");
    if (text) void QRCode.toDataURL(text, { margin: 1, width: 480 }).then((code) => current && setQr(code));
    return () => {
      current = false;
    };
  }, [text]);
  return (
    <Aside title={t("Configuration: %s", clientLabel(client))} close={close}>
      <Notification severity="caution" title={t("Download now")}>
        {t("The private key exists only in this browser. It cannot be recovered after this panel is closed.")}
      </Notification>
      {host ? (
        <>
          <Select label={t("Location")} value={host.ID} onChange={(e) => setId(+e.target.value)} options={locations.map((h) => ({ label: h.Name, value: h.ID }))} help={t("A separate profile for each location, always with the address %s.", client.IP)} />
          {qr && <img className="qr" src={qr} alt={t("QR code of the profile %s for %s", clientLabel(client), host.Name)} />}
          <Button hasIcon onClick={() => save(text, profileName(host), "text/plain")}>
            <Icon name="download" />
            <span>{t("Download %s", profileName(host))}</span>
          </Button>
        </>
      ) : (
        <p>{noPublicHost}</p>
      )}
    </Aside>
  );
};

const stateKind = { connected: "ok", unknown: "warn", disconnected: "off", disabled: "off" } as const;
const stateText = { connected: t("Connected"), unknown: t("Unknown"), disconnected: t("Disconnected"), disabled: t("Disabled") };

export const Clients = () => {
  const { view, now, hosts, policy, hostName, send, busy } = useStore();
  const toast = useToastNotification();
  const [query, setQuery] = useState("");
  const [ip, setIP] = useState<string>();
  const [adding, setAdding] = useState(false);
  const [fresh, setFresh] = useState<{ client: Client; privateKey: string }>();
  const [asking, setAsking] = useState<"rekey" | "remove">();
  const clients = clientList(view).map((c) => ({ ...c, ...clientState(view, c, now) }));
  const picked = clients.find((c) => c.IP === ip);
  const reachable = hosts.some((h) => h.Endpoint);
  const open = (ip?: string, add = false) => {
    setIP(ip);
    setAdding(add);
    setFresh(undefined);
    setAsking(undefined); // the question may be about a client that somebody else has just removed
  };
  // The agent gets only the public key.
  const issue: Issue = async (req, done) => {
    const keys = await newKeys().catch(() => undefined);
    if (!keys) {
      toast.failure(t("Failed"), new Error(t("This browser cannot create an X25519 key. Update it or use the TUI.")));
      return;
    }
    const client = await send<Client>("client", { ...req, PubKey: keys.publicKey }, done, (v) => clientList(v).find((c) => c.PubKey === keys.publicKey));
    if (!client) return;
    open();
    setFresh({ client, privateKey: keys.privateKey });
  };
  const status = (c: (typeof clients)[number]) => <State kind={stateKind[c.state as keyof typeof stateKind]}>{stateText[c.state as keyof typeof stateText]}</State>;
  const access = (c: Client) =>
    userGroups(policy, c.User).join(", ") || (
      <State kind="bad">
        <Link to="/access" state={{ user: c.User }} onClick={(e) => e.stopPropagation()} aria-label={t("No access, assign groups to user %s", c.User)}>
          {t("No access")}
        </Link>
      </State>
    );
  const remove = async (c: Client) => {
    if (await send("client", { Action: "remove", IP: c.IP }, t("Removed client %s", clientLabel(c)))) open();
  };
  return (
    <>
      <Page
        title={t("Clients")}
        search={setQuery}
        action={
          <Button appearance="positive" hasIcon disabled={!reachable} onClick={() => open(undefined, true)}>
            <Icon name="plus" />
            <span>{t("Add client")}</span>
          </Button>
        }
      >
        {!reachable && <Notification severity="caution">{noPublicHost}</Notification>}
        <MainTable
          responsive
          sortable
          headers={head("Name", "User", "Access", "Type", "Address", "Via host", "Last seen", "State")}
          rows={clients
            .filter((c) => `${clientLabel(c)} ${c.IP}`.includes(query.trim().toLowerCase()))
            .map((c) => row(c.IP, c.IP === ip, () => open(c.IP), { Name: [c.Name, c.Name], User: [c.User, c.User], Access: [access(c), userGroups(policy, c.User).join()], Type: [message(clientType(c)), clientType(c)], Address: [<span className="mono">{c.IP}</span>, byNumbers(c.IP)], "Via host": [hostName(c.via), hostName(c.via)], "Last seen": [ago(c.seen, now), c.seen], State: [status(c), c.state] }))}
          emptyStateMsg={t("No matching clients")}
        />
      </Page>
      {adding && <NewClient close={() => open()} issue={issue} />}
      {fresh && <Config {...fresh} close={() => open()} />}
      {picked && (
        <Aside title={clientLabel(picked)} close={() => open()}>
          <div className="panel-actions">
            <Button disabled={busy} onClick={() => void send("client", { Action: picked.Disabled ? "enable" : "disable", IP: picked.IP }, picked.Disabled ? t("Enabled client %s", clientLabel(picked)) : t("Disabled client %s", clientLabel(picked)))}>
              {picked.Disabled ? t("Enable") : t("Disable")}
            </Button>
            <Button disabled={busy || !reachable} onClick={() => setAsking("rekey")}>
              {t("Replace key")}
            </Button>
            <Button appearance="negative" disabled={busy} onClick={() => setAsking("remove")}>
              {t("Remove")}
            </Button>
          </div>
          {!reachable && <p className="u-text--muted">{noPublicHost}</p>}
          <Details rows={[[t("State"), status(picked)], [t("User"), picked.User], [t("Access"), access(picked)], [t("Type"), message(clientType(picked))], [t("Address"), <span className="mono">{picked.IP}</span>], [t("Via host"), hostName(picked.via)], [t("Last seen"), ago(picked.seen, now)], [t("Keepalive"), `${picked.Keepalive} s`], [t("Public key"), <span className="mono">{picked.PubKey}</span>]]} />
          <p className="u-text--muted">{t("The configuration cannot be downloaded again, because the server does not know the private key. To replace a lost profile, replace the key.")}</p>
        </Aside>
      )}
      {picked && asking === "rekey" && (
        <Danger title={t("Replace the key of %s?", clientLabel(picked))} action={t("Replace the key")} close={() => setAsking(undefined)} run={() => void issue({ Action: "rekey", IP: picked.IP }, t("Replaced the key of client %s", clientLabel(picked)))}>
          <p>{t("The existing profiles will stop working on all hosts. The address %s stays the same.", picked.IP)}</p>
        </Danger>
      )}
      {picked && asking === "remove" && (
        <Danger title={t("Remove client %s?", clientLabel(picked))} action={t("Remove client")} close={() => setAsking(undefined)} run={() => void remove(picked)}>
          <p>{t("The device will lose access on all hosts. The address %s will stay blocked, so that the old device cannot come back.", picked.IP)}</p>
        </Danger>
      )}
    </>
  );
};

export const Hosts = () => {
  const { view, hosts, send, busy } = useStore();
  const [id, setId] = useState<number>();
  const [command, setCommand] = useState("");
  const [removing, setRemoving] = useState(false);
  const picked = hosts.find((h) => h.ID === id);
  const self = picked?.ID === view.Self;
  const lastPublic = !!picked?.Endpoint && hosts.filter((h) => h.Endpoint).length === 1;
  const open = (id?: number) => {
    setId(id);
    setRemoving(false); // the question may be about a host that somebody else has just removed
  };
  const count = (h: Host) => view.Status[h.ID]?.Instances?.length ?? 0;
  const invite = async () => setCommand((await send<{ Command: string }>("invite", null, t("Invite created")))?.Command ?? "");
  const remove = async (h: Host) => {
    if (await send("remove", h.ID, t("Removed host %s", h.Name))) open();
  };
  return (
    <>
      <Page
        title={t("Hosts")}
        action={
          <Button appearance="positive" hasIcon disabled={busy} onClick={() => void invite()}>
            <Icon name="plus" />
            <span>{t("Add host")}</span>
          </Button>
        }
      >
        <MainTable
          responsive
          sortable
          headers={head("Name", "Kind", "Address", "Instances", "Version", "State")}
          rows={hosts.map((h) => row(String(h.ID), h.ID === id, () => open(h.ID), { Name: [h.Name, h.Name], Kind: [hostKind(h), hostKind(h)], Address: [<span className="mono">{hostIP(h.ID)}</span>, h.ID], Instances: [count(h), count(h)], Version: [view.Status[h.ID]?.Version || "—", byNumbers(view.Status[h.ID]?.Version ?? "")], State: [<Online host={h} />, stale(view, h.ID) ? 0 : 1] }))}
        />
      </Page>
      {picked && (
        <Aside title={picked.Name} close={() => open()}>
          <Details rows={[[t("State"), <Online host={picked} />], [t("Kind"), hostKind(picked)], [t("Address in the network"), <span className="mono">{hostIP(picked.ID)}</span>], [t("Public address"), picked.Endpoint ? <span className="mono">{picked.Endpoint}</span> : t("none")], [t("Firewall"), <Wall host={picked} />], ["Incus", <Webui host={picked.ID} />], ...hosts.filter((h) => h.ID !== picked.ID).map((h): [string, ReactNode] => [t("To %s", h.Name), stale(view, picked.ID) ? "—" : message(path(view, picked.ID, h.ID))])]} />
          <Button appearance="negative" onClick={() => setRemoving(true)} disabled={busy || self || lastPublic}>
            {t("Remove from the network")}
          </Button>
          {self ? <p className="u-text--muted">{t("The panel runs on this host. It can only be removed from another host.")}</p> : lastPublic && <p className="u-text--muted">{t("This is the only public host; the network will fall apart without it.")}</p>}
        </Aside>
      )}
      {command && (
        <Modal close={() => setCommand("")} title={t("Add host")} buttonRow={<Button onClick={() => setCommand("")}>{t("Close")}</Button>}>
          <p>{t("Run this command on the new host. The invite works once and is valid for an hour:")}</p>
          <pre className="p-code-snippet__block wrap">
            {command}
          </pre>
          <p>{t("The host needs internet access. On a public host add --endpoint with its IP address and open UDP ports 51820 and 51821.")}</p>
        </Modal>
      )}
      {removing && picked && (
        <Danger title={t("Remove host %s?", picked.Name)} action={t("Remove host")} close={() => setRemoving(false)} run={() => void remove(picked)}>
          <p>{t("The host will lose its connection to the network. Joining again requires a new invite.")}</p>
          {count(picked) > 0 && <p>{t("Its instances (%s) will lose contact with the others and their addresses will be released.", count(picked))}</p>}
        </Danger>
      )}
    </>
  );
};

const DnsSettings = () => {
  const { view, send, busy } = useStore();
  const { DNS, Search } = view.State.Settings;
  const [servers, setServers] = useState(DNS?.join(", ") ?? "");
  const [search, setSearch] = useState(Search?.join(", ") ?? "");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void send("dns", { DNS: splitList(servers), Search: splitList(search) }, t("DNS settings saved"));
  };
  return (
    <section className="setting">
      <h2 className="p-heading--5">DNS</h2>
      <p>{t("The settings go to the net0 network and to new client profiles. In existing profiles the DNS line must be changed by hand.")}</p>
      <form onSubmit={submit}>
        <Input label={t("DNS servers")} type="text" value={servers} onChange={(e) => setServers(e.target.value)} help={t("IPv4 addresses separated by commas. Empty: the profile does not change the DNS of the device.")} />
        <Input label={t("Search domains")} type="text" value={search} onChange={(e) => setSearch(e.target.value)} help={t("Separated by commas. In profiles they work only together with DNS servers.")} />
        <Button type="submit" disabled={busy}>
          {t("Save")}
        </Button>
      </form>
    </section>
  );
};

// ThemeSwitcher from the library is only in English and does not tell a screen reader which theme is on.
const ThemeSetting = () => {
  const [theme, setTheme] = useState(loadTheme);
  const change = (value: string) => {
    localStorage.setItem("theme", value); // loadTheme reads it
    applyTheme(value);
    setTheme(value);
  };
  return <Select label={t("Theme")} value={theme} onChange={(e) => change(e.target.value)} options={[{ label: t("Dark"), value: "dark" }, { label: t("Light"), value: "light" }, { label: t("Same as the system"), value: "system" }]} />;
};

export const Settings = () => {
  const { view } = useStore();
  return (
    <Page title={t("Settings")}>
      <DnsSettings key={String(view.State.Settings.Updated)} />
      <section className="setting">
        <h2 className="p-heading--5">{t("Appearance")}</h2>
        <ThemeSetting />
      </section>
    </Page>
  );
};
