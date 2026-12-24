// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Input, MainTable, Notification, Select } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { Link } from "react-router-dom";
import type { Host, Rule } from "./api";
import { t } from "./i18n";
import { Icon } from "./Icon";
import { hostIP, stale } from "./model";
import { useStore } from "./store";
import { Aside, Danger, head, Page, State } from "./ui";

export const Wall = ({ host }: { host: Host }) => {
  const { view, policy, version } = useStore();
  if (stale(view, host.ID)) return <State kind="warn">{t("Unknown state")}</State>;
  if (String(view.Status[host.ID]?.Policy) !== version) return <State kind="warn">{t("Changing")}</State>;
  return policy.Locked.includes(host.ID) ? <State kind="ok">{t("On")}</State> : <State kind="off">{t("Off")}</State>;
};

type NewPort = Omit<Rule, "ID">;

const NewRule = ({ close, done }: { close: () => void; done: (r: NewPort) => void }) => {
  const { hosts, busy } = useStore();
  const [host, setHost] = useState("");
  const [ports, setPorts] = useState("");
  const [proto, setProto] = useState("tcp");
  const [source, setSource] = useState("cidr");
  const [cidr, setCidr] = useState("");
  const [note, setNote] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    done({ Host: +host, Proto: proto, Ports: ports.replaceAll(" ", ""), From: source === "cidr" ? cidr.trim() : source, Note: note.trim() });
  };
  return (
    <Aside title={t("Open port")} close={close}>
      <form onSubmit={submit}>
        <Select
          label={t("Host")}
          required
          value={host}
          onChange={(e) => setHost(e.target.value)}
          options={[{ label: t("Select a host"), value: "", disabled: true }, { label: t("All hosts"), value: "0" }, ...hosts.map((h) => ({ label: h.Name, value: String(h.ID) }))]}
        />
        <Input label={t("Port")} type="text" required value={ports} onChange={(e) => setPorts(e.target.value)} help={t("One port or a range, e.g. 443 or 8000-8100.")} />
        <Select label={t("Protocol")} value={proto} onChange={(e) => setProto(e.target.value)} options={[{ label: "TCP", value: "tcp" }, { label: "UDP", value: "udp" }]} />
        <Select label={t("Access from")} value={source} onChange={(e) => setSource(e.target.value)} options={[{ label: t("Selected network (CIDR)"), value: "cidr" }, { label: t("Internet"), value: "internet" }]} />
        {source === "cidr" && <Input label={t("Network")} type="text" required value={cidr} onChange={(e) => setCidr(e.target.value)} help={t("Outside the Hostweave network, e.g. 203.0.113.0/24 or 2001:db8::/32.")} />}
        {source === "internet" && (
          <Notification severity="caution" title={t("Access for the whole internet")}>
            {t("Anyone can connect to the port. The service should be up to date and require a login.")}
          </Notification>
        )}
        <Input label={t("Description")} type="text" value={note} onChange={(e) => setNote(e.target.value)} help={t("Optional, up to 60 characters.")} maxLength={60} />
        <Button type="submit" appearance="positive" disabled={busy}>
          {t("Open port")}
        </Button>
      </form>
    </Aside>
  );
};

export const Firewall = () => {
  const { view, hosts, policy, change, busy, hostName } = useStore();
  const [adding, setAdding] = useState(false);
  const [danger, setDanger] = useState<{ title: string; text: string; action: string; run: () => void }>();

  const rules = [...policy.Rules].sort((a, b) => a.Host - b.Host || parseInt(a.Ports) - parseInt(b.Ports));
  const isLocked = (h: Host) => policy.Locked.includes(h.ID);
  const ruleHost = (r: NewPort) => (r.Host ? hostName(r.Host) : t("all"));
  const describe = (r: NewPort) => t("%s/%s, host: %s, access from: %s", r.Ports, r.Proto, ruleHost(r), r.From);

  const enable = (h: Host) =>
    setDanger({
      title: t("Turn on the firewall on %s?", h.Name),
      text: t("Only WireGuard and the ports opened by rules will be reachable from the internet."),
      action: t("Turn on the firewall"),
      run: () => void change({ Action: "lock", Host: h.ID }, t("Turned on the firewall on %s", h.Name)),
    });
  const disable = (h: Host) =>
    setDanger({
      title: t("Turn off the firewall on %s?", h.Name),
      text: t("The ports of this host, including SSH, will be reachable from the internet."),
      action: t("Turn off the firewall"),
      run: () => void change({ Action: "unlock", Host: h.ID }, t("Turned off the firewall on %s", h.Name)),
    });
  const add = async (r: NewPort) => {
    if (await change({ Action: "open", Rule: r }, t("Opened port %s", describe(r)))) setAdding(false);
  };
  const request = (r: NewPort) => {
    if (r.From !== "internet") return void add(r);
    setDanger({ title: t("Open port %s/%s to the internet?", r.Ports, r.Proto), text: t("Anyone on the internet can connect to the port. Host: %s.", ruleHost(r)), action: t("Open port"), run: () => void add(r) });
  };
  const remove = (r: Rule) =>
    setDanger({
      title: t("Close port %s/%s?", r.Ports, r.Proto),
      text: `${t("Host: %s, access from: %s.", ruleHost(r), r.From)}${hosts.some((h) => !isLocked(h) && (!r.Host || r.Host === h.ID)) ? ` ${t("Where the firewall is off, the port will stay reachable from the internet.")}` : ""}`,
      action: t("Close port"),
      run: () => void change({ Action: "close", Rule: { ID: r.ID } }, t("Closed port %s", describe(r))),
    });

  return (
    <>
      <Page
        title={t("Firewall")}
        action={
          <Button appearance="positive" hasIcon onClick={() => setAdding(true)}>
            <Icon name="plus" />
            <span>{t("Open port")}</span>
          </Button>
        }
      >
        <p>
          {t("When on, the firewall closes the ports of the host to the internet by default. When off, the ports are reachable from the internet. The rules do not apply to VPN clients, their access is set by groups on the page")} <Link to="/access">{t("Access")}</Link>.
        </p>
        <h2 className="p-heading--5">{t("Firewall on hosts")}</h2>
        <MainTable
          responsive
          headers={head("Host", "Address", "Firewall", "Action")}
          rows={hosts.map((h) => ({
            key: h.ID,
            columns: [
              { content: h.Name, role: "rowheader" },
              { content: hostIP(h.ID), className: "mono" },
              { content: <Wall host={h} /> },
              {
                content: (
                  <Button dense className="u-no-margin--bottom" disabled={busy || stale(view, h.ID)} aria-label={isLocked(h) ? t("Turn off the firewall on %s", h.Name) : t("Turn on the firewall on %s", h.Name)} onClick={() => (isLocked(h) ? disable : enable)(h)}>
                    {isLocked(h) ? t("Turn off") : t("Turn on")}
                  </Button>
                ),
              },
            ],
          }))}
        />
        <h2 className="p-heading--5">{t("Open ports")}</h2>
        <p>{t("Rules only open ports, so their order does not matter.")}</p>
        <MainTable
          responsive
          headers={head("Port", "Host", "Access from", "Description", "Action")}
          rows={[
            { key: "wireguard", columns: [{ content: "51820-51821/udp", className: "mono", role: "rowheader" }, { content: t("all") }, { content: "internet" }, { content: "WireGuard" }, { content: <span className="u-text--muted">{t("Permanent rule")}</span> }] },
            ...rules.map((r) => ({
              key: r.ID,
              columns: [
                { content: `${r.Ports}/${r.Proto}`, className: "mono", role: "rowheader" },
                { content: ruleHost(r) },
                { content: r.From },
                { content: r.Note || "—", className: "wrap" },
                {
                  content: (
                    <Button dense className="u-no-margin--bottom" disabled={busy} aria-label={t("Close port %s", describe(r))} onClick={() => remove(r)}>
                      {t("Close")}
                    </Button>
                  ),
                },
              ],
            })),
          ]}
        />
      </Page>
      {adding && <NewRule close={() => setAdding(false)} done={request} />}
      {danger && (
        <Danger title={danger.title} action={danger.action} run={danger.run} close={() => setDanger(undefined)}>
          <p>{danger.text}</p>
        </Danger>
      )}
    </>
  );
};
