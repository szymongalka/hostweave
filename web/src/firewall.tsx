// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Input, MainTable, Modal, Notification, Select } from "@canonical/react-components";
import { type FormEvent, useEffect, useState } from "react";
import { cidrError, type Host, hostIP, normCIDR, normPorts, noteError, portsError, type Rule, sameRule, sortRules, trialLock } from "./data";
import { Icon } from "./Icon";
import { useStore } from "./store";
import { Aside, Danger, head, Page, State } from "./ui";

export const Wall = ({ host }: { host: Host }) => {
  const { trialUntil } = host;
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!trialUntil) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [trialUntil]);
  if (trialUntil) {
    const left = Math.max(0, Math.ceil((trialUntil - now) / 1000));
    return <State kind="warn">{`Próba, cofnie się za ${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`}</State>;
  }
  return host.locked ? <State kind="ok">Włączona</State> : <State kind="off">Wyłączona</State>;
};

const sources = { internet: "internet", external: "klienci zewnętrzni" };
const fromText = (from: string) => sources[from as keyof typeof sources] ?? from;

const NewRule = ({ close, done }: { close: () => void; done: (r: Rule) => void }) => {
  const { hosts, rules } = useStore();
  const [host, setHost] = useState("");
  const [ports, setPorts] = useState("");
  const [proto, setProto] = useState<Rule["proto"]>("tcp");
  const [source, setSource] = useState("external");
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
  const rule: Rule = { host: +host, proto, ports: normPorts(ports), from: source === "cidr" ? (normCIDR(cidr) ?? "") : source, note: note.trim() };
  const duplicate = valid && rules.some((r) => sameRule(r, rule));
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
        <Select label="Dostęp z" value={source} onChange={(e) => setSource(e.target.value)} options={[{ label: "Klienci zewnętrzni", value: "external" }, { label: "Wybrana sieć (CIDR)", value: "cidr" }, { label: "Internet", value: "internet" }]} />
        {source === "cidr" && <Input label="Sieć" type="text" required value={cidr} onChange={(e) => setCidr(e.target.value)} help="Np. 203.0.113.0/24 lub 2001:db8::/32." error={tried && errors.cidr} />}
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
  const { hosts, setHosts, rules, setRules, hostName, note } = useStore();
  const [adding, setAdding] = useState(false);
  const [closing, setClosing] = useState<Rule>();
  const [danger, setDanger] = useState<{ title: string; text: string; action: string; run: () => void }>();

  const setWall = (id: number, wall: Pick<Host, "locked" | "trialUntil">) => setHosts((l) => l.map((h) => (h.id === id ? { ...h, ...wall } : h)));
  const ruleHost = (r: Rule) => (r.host ? hostName(r.host) : "wszystkie");
  const describe = (r: Rule) => `${r.ports}/${r.proto}, host: ${ruleHost(r)}, dostęp z: ${fromText(r.from)}`;

  const enable = (h: Host) =>
    setDanger({
      title: `Włączyć zaporę na ${h.name}?`,
      text: "Z internetu dostępne będą tylko WireGuard i porty otwarte regułami. Zapora zadziała na próbę: sprawdź dostęp przez VPN i potwierdź go w ciągu 2 minut, inaczej zmiana się cofnie.",
      action: "Włącz na próbę",
      run: () => {
        setWall(h.id, { locked: false, trialUntil: Date.now() + trialLock });
        note(`Włączono próbnie zaporę na ${h.name}`);
      },
    });
  const disable = (h: Host) =>
    setDanger({
      title: `Wyłączyć zaporę na ${h.name}?`,
      text: "Porty tego hosta, w tym SSH, będą dostępne z internetu.",
      action: "Wyłącz zaporę",
      run: () => {
        setWall(h.id, { locked: false, trialUntil: undefined });
        note(`Wyłączono zaporę na ${h.name}`);
      },
    });
  const confirm = (h: Host) => {
    setWall(h.id, { locked: true, trialUntil: undefined });
    note(`Potwierdzono zaporę na ${h.name}`);
  };
  const add = (r: Rule) => {
    setRules((l) => sortRules([...l, r]));
    setAdding(false);
    note(`Otwarto port ${describe(r)}`);
  };
  const request = (r: Rule) => {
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
          Włączona zapora domyślnie zamyka porty hosta od strony internetu. Przy wyłączonej zaporze porty są dostępne z internetu. Klienci zewnętrzni zawsze potrzebują reguły, a hosty i klienci wewnętrzni mają dostęp bez niej.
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
                  <Button dense className="u-no-margin--bottom" appearance={h.trialUntil ? "positive" : ""} disabled={!h.online} aria-label={`${h.trialUntil ? "Potwierdź" : h.locked ? "Wyłącz" : "Włącz"} zaporę na ${h.name}`} onClick={() => (h.trialUntil ? confirm : h.locked ? disable : enable)(h)}>
                    {h.trialUntil ? "Potwierdź" : h.locked ? "Wyłącz" : "Włącz"}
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
              key: `${r.host} ${r.proto} ${r.ports} ${r.from}`,
              columns: [
                { content: `${r.ports}/${r.proto}`, className: "mono", role: "rowheader" },
                { content: ruleHost(r) },
                { content: fromText(r.from) },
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
                  setRules((l) => l.filter((r) => r !== closing));
                  setClosing(undefined);
                  note(`Zamknięto port ${describe(closing)}`);
                }}
              >
                Zamknij port
              </Button>
            </>
          }
        >
          <p>
            Reguła zniknie. Host: {ruleHost(closing)}, dostęp z: {fromText(closing.from)}.
          </p>
          {hosts.some((h) => !h.locked && !h.trialUntil && (!closing.host || closing.host === h.id)) && <p>Tam, gdzie zapora jest wyłączona, port pozostanie dostępny z internetu.</p>}
        </Modal>
      )}
    </>
  );
};
