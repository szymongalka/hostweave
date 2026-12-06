// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Input, MainTable, Modal, Notification, Select } from "@canonical/react-components";
import { type FormEvent, useState } from "react";
import { Link } from "react-router-dom";
import { cidrError, type Host, hostIP, normCIDR, normPorts, noteError, portsError, type Rule, sameRule, sortRules } from "./data";
import { Icon } from "./Icon";
import { useStore } from "./store";
import { Aside, Danger, head, Page, State } from "./ui";

export const Wall = ({ host }: { host: Host }) => (useStore().policy.locked.includes(host.id) ? <State kind="ok">Włączona</State> : <State kind="off">Wyłączona</State>);

type NewPort = Omit<Rule, "id">;

const NewRule = ({ close, done }: { close: () => void; done: (r: NewPort) => void }) => {
  const { hosts, policy } = useStore();
  const [host, setHost] = useState("");
  const [ports, setPorts] = useState("");
  const [proto, setProto] = useState<Rule["proto"]>("tcp");
  const [source, setSource] = useState("cidr");
  const [cidr, setCidr] = useState("");
  const [note, setNote] = useState("");
  const [tried, setTried] = useState(false);

  const errors = {
    host: host ? undefined : "Wybierz host.",
    ports: portsError(ports, proto),
    cidr: source === "cidr" ? cidrError(cidr) : undefined,
    note: noteError(note),
  };
  const valid = !Object.values(errors).some(Boolean);
  const rule: NewPort = { host: +host, proto, ports: normPorts(ports), from: source === "cidr" ? (normCIDR(cidr) ?? "") : source, note: note.trim() };
  const duplicate = valid && policy.rules.some((r) => sameRule(r, rule));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (valid && !duplicate) done(rule);
  };
  return (
    <Aside title="Otwórz port" close={close}>
      <form onSubmit={submit} noValidate>
        <Select
          label="Host"
          required
          value={host}
          onChange={(e) => setHost(e.target.value)}
          options={[{ label: "Wybierz host", value: "", disabled: true }, { label: "Wszystkie hosty", value: "0" }, ...hosts.map((h) => ({ label: h.name, value: String(h.id) }))]}
          error={tried && errors.host}
        />
        <Input label="Port" type="text" required value={ports} onChange={(e) => setPorts(e.target.value)} help="Jeden port albo zakres, np. 443 lub 8000-8100." error={tried && errors.ports} />
        <Select label="Protokół" value={proto} onChange={(e) => setProto(e.target.value as Rule["proto"])} options={[{ label: "TCP", value: "tcp" }, { label: "UDP", value: "udp" }]} />
        <Select label="Dostęp z" value={source} onChange={(e) => setSource(e.target.value)} options={[{ label: "Wybrana sieć (CIDR)", value: "cidr" }, { label: "Internet", value: "internet" }]} />
        {source === "cidr" && <Input label="Sieć" type="text" required value={cidr} onChange={(e) => setCidr(e.target.value)} help="Spoza sieci Hostweave, np. 203.0.113.0/24 lub 2001:db8::/32." error={tried && errors.cidr} />}
        {source === "internet" && (
          <Notification severity="caution" title="Dostęp dla całego internetu">
            Z portem połączy się każdy. Usługa powinna być aktualna i wymagać logowania.
          </Notification>
        )}
        <Input label="Opis" type="text" value={note} onChange={(e) => setNote(e.target.value)} help="Opcjonalny, do 60 znaków." error={tried && errors.note} />
        {duplicate && <Notification severity="negative">Taka reguła już istnieje.</Notification>}
        <Button type="submit" appearance="positive">
          Otwórz port
        </Button>
      </form>
    </Aside>
  );
};

export const Firewall = () => {
  const { hosts, policy, change, hostName } = useStore();
  const [adding, setAdding] = useState(false);
  const [closing, setClosing] = useState<Rule>();
  const [danger, setDanger] = useState<{ title: string; text: string; action: string; run: () => void }>();

  const { rules } = policy;
  const isLocked = (h: Host) => policy.locked.includes(h.id);
  const ruleHost = (r: NewPort) => (r.host ? hostName(r.host) : "wszystkie");
  const describe = (r: NewPort) => `${r.ports}/${r.proto}, host: ${ruleHost(r)}, dostęp z: ${r.from}`;

  const enable = (h: Host) =>
    setDanger({
      title: `Włączyć zaporę na ${h.name}?`,
      text: "Z internetu dostępne będą tylko WireGuard i porty otwarte regułami.",
      action: "Włącz zaporę",
      run: () => change(`Włączono zaporę na ${h.name}`, (p) => ({ ...p, locked: [...p.locked.filter((id) => id !== h.id), h.id].sort((a, b) => a - b) })),
    });
  const disable = (h: Host) =>
    setDanger({
      title: `Wyłączyć zaporę na ${h.name}?`,
      text: "Porty tego hosta, w tym SSH, będą dostępne z internetu.",
      action: "Wyłącz zaporę",
      run: () => change(`Wyłączono zaporę na ${h.name}`, (p) => ({ ...p, locked: p.locked.filter((id) => id !== h.id) })),
    });
  const add = (r: NewPort) => {
    change(`Otwarto port ${describe(r)}`, (p) => ({ ...p, rules: sortRules([...p.rules, { ...r, id: Math.max(0, ...p.rules.map((o) => o.id)) + 1 }]) }));
    setAdding(false);
  };
  const request = (r: NewPort) => {
    if (r.from !== "internet") return add(r);
    setDanger({ title: `Otworzyć port ${r.ports}/${r.proto} na internet?`, text: `Z portem połączy się każdy w internecie. Host: ${ruleHost(r)}.`, action: "Otwórz port", run: () => add(r) });
  };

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
            key: h.id,
            columns: [
              { content: h.name, role: "rowheader" },
              { content: hostIP(h.id), className: "mono" },
              { content: <Wall host={h} /> },
              {
                content: (
                  <Button dense className="u-no-margin--bottom" disabled={!h.online} aria-label={`${isLocked(h) ? "Wyłącz" : "Włącz"} zaporę na ${h.name}`} onClick={() => (isLocked(h) ? disable : enable)(h)}>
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
              key: r.id,
              columns: [
                { content: `${r.ports}/${r.proto}`, className: "mono", role: "rowheader" },
                { content: ruleHost(r) },
                { content: r.from },
                { content: r.note || "—", className: "wrap" },
                {
                  content: (
                    <Button dense className="u-no-margin--bottom" aria-label={`Zamknij port ${describe(r)}`} onClick={() => setClosing(r)}>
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
      {danger && <Danger {...danger} close={() => setDanger(undefined)} />}
      {closing && (
        <Modal
          close={() => setClosing(undefined)}
          title={`Zamknąć port ${closing.ports}/${closing.proto}?`}
          buttonRow={
            <>
              <Button onClick={() => setClosing(undefined)}>Anuluj</Button>
              <Button
                appearance="negative"
                onClick={() => {
                  change(`Zamknięto port ${describe(closing)}`, (p) => ({ ...p, rules: p.rules.filter((r) => r.id !== closing.id) }));
                  setClosing(undefined);
                }}
              >
                Zamknij port
              </Button>
            </>
          }
        >
          <p>
            Reguła zniknie. Host: {ruleHost(closing)}, dostęp z: {closing.from}.
          </p>
          {hosts.some((h) => !isLocked(h) && (!closing.host || closing.host === h.id)) && <p>Tam, gdzie zapora jest wyłączona, port pozostanie dostępny z internetu.</p>}
        </Modal>
      )}
    </>
  );
};
