// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Input, MainTable, Notification, Select } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { Link } from "react-router-dom";
import type { Host, Rule } from "./api";
import { Icon } from "./Icon";
import { hostIP, stale } from "./model";
import { useStore } from "./store";
import { Aside, Danger, head, Page, State } from "./ui";

export const Wall = ({ host }: { host: Host }) => {
  const { view, policy, version } = useStore();
  if (stale(view, host.ID)) return <State kind="warn">Nieznana</State>;
  if (String(view.Status[host.ID]?.Policy) !== version) return <State kind="warn">W trakcie zmiany</State>;
  return policy.Locked.includes(host.ID) ? <State kind="ok">Włączona</State> : <State kind="off">Wyłączona</State>;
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
    <Aside title="Otwórz port" close={close}>
      <form onSubmit={submit}>
        <Select
          label="Host"
          required
          value={host}
          onChange={(e) => setHost(e.target.value)}
          options={[{ label: "Wybierz host", value: "", disabled: true }, { label: "Wszystkie hosty", value: "0" }, ...hosts.map((h) => ({ label: h.Name, value: String(h.ID) }))]}
        />
        <Input label="Port" type="text" required value={ports} onChange={(e) => setPorts(e.target.value)} help="Jeden port albo zakres, np. 443 lub 8000-8100." />
        <Select label="Protokół" value={proto} onChange={(e) => setProto(e.target.value)} options={[{ label: "TCP", value: "tcp" }, { label: "UDP", value: "udp" }]} />
        <Select label="Dostęp z" value={source} onChange={(e) => setSource(e.target.value)} options={[{ label: "Wybrana sieć (CIDR)", value: "cidr" }, { label: "Internet", value: "internet" }]} />
        {source === "cidr" && <Input label="Sieć" type="text" required value={cidr} onChange={(e) => setCidr(e.target.value)} help="Spoza sieci Hostweave, np. 203.0.113.0/24 lub 2001:db8::/32." />}
        {source === "internet" && (
          <Notification severity="caution" title="Dostęp dla całego internetu">
            Z portem połączy się każdy. Usługa powinna być aktualna i wymagać logowania.
          </Notification>
        )}
        <Input label="Opis" type="text" value={note} onChange={(e) => setNote(e.target.value)} help="Opcjonalny, do 60 znaków." maxLength={60} />
        <Button type="submit" appearance="positive" disabled={busy}>
          Otwórz port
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
  const ruleHost = (r: NewPort) => (r.Host ? hostName(r.Host) : "wszystkie");
  const describe = (r: NewPort) => `${r.Ports}/${r.Proto}, host: ${ruleHost(r)}, dostęp z: ${r.From}`;

  const enable = (h: Host) =>
    setDanger({
      title: `Włączyć zaporę na ${h.Name}?`,
      text: "Z internetu dostępne będą tylko WireGuard i porty otwarte regułami.",
      action: "Włącz zaporę",
      run: () => void change({ Action: "lock", Host: h.ID }, `Włączono zaporę na ${h.Name}`),
    });
  const disable = (h: Host) =>
    setDanger({
      title: `Wyłączyć zaporę na ${h.Name}?`,
      text: "Porty tego hosta, w tym SSH, będą dostępne z internetu.",
      action: "Wyłącz zaporę",
      run: () => void change({ Action: "unlock", Host: h.ID }, `Wyłączono zaporę na ${h.Name}`),
    });
  const add = async (r: NewPort) => {
    if (await change({ Action: "open", Rule: r }, `Otwarto port ${describe(r)}`)) setAdding(false);
  };
  const request = (r: NewPort) => {
    if (r.From !== "internet") return void add(r);
    setDanger({ title: `Otworzyć port ${r.Ports}/${r.Proto} na internet?`, text: `Z portem połączy się każdy w internecie. Host: ${ruleHost(r)}.`, action: "Otwórz port", run: () => void add(r) });
  };
  const remove = (r: Rule) =>
    setDanger({
      title: `Zamknąć port ${r.Ports}/${r.Proto}?`,
      text: `Host: ${ruleHost(r)}, dostęp z: ${r.From}.${hosts.some((h) => !isLocked(h) && (!r.Host || r.Host === h.ID)) ? " Tam, gdzie zapora jest wyłączona, port pozostanie dostępny z internetu." : ""}`,
      action: "Zamknij port",
      run: () => void change({ Action: "close", Rule: { ID: r.ID } }, `Zamknięto port ${describe(r)}`),
    });

  return (
    <>
      <Page
        title="Firewall"
        action={
          <Button appearance="positive" hasIcon onClick={() => setAdding(true)}>
            <Icon name="plus" />
            <span>Otwórz port</span>
          </Button>
        }
      >
        <p>
          Włączona zapora domyślnie zamyka porty hosta od strony internetu. Przy wyłączonej zaporze porty są dostępne z internetu. Reguły nie dotyczą klientów VPN, ich dostęp ustawiają grupy na stronie <Link to="/dostep">Dostęp</Link>.
        </p>
        <h2 className="p-heading--5">Zapora na hostach</h2>
        <MainTable
          responsive
          headers={head("Host", "Adres", "Zapora", "Działanie")}
          rows={hosts.map((h) => ({
            key: h.ID,
            columns: [
              { content: h.Name, role: "rowheader" },
              { content: hostIP(h.ID), className: "mono" },
              { content: <Wall host={h} /> },
              {
                content: (
                  <Button dense className="u-no-margin--bottom" disabled={busy || stale(view, h.ID)} aria-label={`${isLocked(h) ? "Wyłącz" : "Włącz"} zaporę na ${h.Name}`} onClick={() => (isLocked(h) ? disable : enable)(h)}>
                    {isLocked(h) ? "Wyłącz" : "Włącz"}
                  </Button>
                ),
              },
            ],
          }))}
        />
        <h2 className="p-heading--5">Otwarte porty</h2>
        <p>Reguły tylko otwierają porty, więc ich kolejność nie ma znaczenia.</p>
        <MainTable
          responsive
          headers={head("Port", "Host", "Dostęp z", "Opis", "Działanie")}
          rows={[
            { key: "wireguard", columns: [{ content: "51820-51821/udp", className: "mono", role: "rowheader" }, { content: "wszystkie" }, { content: "internet" }, { content: "WireGuard" }, { content: <span className="u-text--muted">Stała reguła</span> }] },
            ...rules.map((r) => ({
              key: r.ID,
              columns: [
                { content: `${r.Ports}/${r.Proto}`, className: "mono", role: "rowheader" },
                { content: ruleHost(r) },
                { content: r.From },
                { content: r.Note || "—", className: "wrap" },
                {
                  content: (
                    <Button dense className="u-no-margin--bottom" disabled={busy} aria-label={`Zamknij port ${describe(r)}`} onClick={() => remove(r)}>
                      Zamknij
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
