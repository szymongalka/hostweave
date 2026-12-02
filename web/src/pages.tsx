// SPDX-License-Identifier: AGPL-3.0-or-later

import { AppMain, Button, Card, Input, MainTable, Modal, Notification, SearchBox, Select, SidePanel, ThemeSwitcher } from "@canonical/react-components";
import QRCode from "qrcode";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { brand } from "./brand";
import { type Client, clientConfig, freeIP, type Host, hostIP, type Instance, newKeys } from "./data";
import { Icon } from "./Icon";
import { useStore } from "./store";

const State = ({ kind, children }: { kind: "ok" | "warn" | "bad" | "off"; children: ReactNode }) => (
  <span className="state">
    <i className={`dot ${kind}`} aria-hidden="true" />
    {children}
  </span>
);

const instanceState = (s: Instance["status"]) => <State kind={s === "Działa" ? "ok" : s === "Przenoszenie" ? "warn" : "off"}>{s}</State>;

const Page = ({ title, search, action, children }: { title: string; search?: (v: string) => void; action?: ReactNode; children: ReactNode }) => (
  <AppMain id="main-content">
    <div className="p-panel">
      <div className="p-panel__header page-header">
        <div className="left">
          <h1 className="p-heading--4 u-no-margin--bottom">{title}</h1>
          {search && (
            <div className="search">
              <SearchBox placeholder="Szukaj" onChange={search} />
            </div>
          )}
        </div>
        {action}
      </div>
      <div className="p-panel__content page-body">{children}</div>
    </div>
  </AppMain>
);

const Details = ({ rows }: { rows: [string, ReactNode][] }) => (
  <table className="detail">
    <tbody>
      {rows.map(([k, v]) => (
        <tr key={k}>
          <th>{k}</th>
          <td>{v}</td>
        </tr>
      ))}
    </tbody>
  </table>
);

const Aside = ({ title, close, children }: { title: string; close: () => void; children: ReactNode }) => (
  <SidePanel pinned width="narrow">
    <SidePanel.Sticky>
      <SidePanel.Header>
        <SidePanel.HeaderTitle>{title}</SidePanel.HeaderTitle>
        <SidePanel.HeaderControls>
          <Button appearance="base" className="u-no-margin--bottom" hasIcon aria-label="Zamknij" onClick={close}>
            <Icon name="close" />
          </Button>
        </SidePanel.HeaderControls>
      </SidePanel.Header>
    </SidePanel.Sticky>
    <SidePanel.Content>{children}</SidePanel.Content>
  </SidePanel>
);

// Groźne operacje: opis skutku i kod TOTP.
const Danger = ({ title, text, action, close, run }: { title: string; text: string; action: string; close: () => void; run: () => void }) => {
  const [code, setCode] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (/^\d{6}$/.test(code)) {
      run();
      close();
    }
  };
  return (
    <Modal close={close} title={title}>
      <form onSubmit={submit}>
        <p>{text}</p>
        <Input label="Kod TOTP" type="text" inputMode="numeric" autoComplete="one-time-code" maxLength={6} help="Makieta przyjmie dowolne 6 cyfr." value={code} onChange={(e) => setCode(e.target.value)} />
        <footer className="p-modal__footer">
          <Button type="button" onClick={close}>
            Anuluj
          </Button>
          <Button type="submit" appearance="negative" disabled={!/^\d{6}$/.test(code)}>
            {action}
          </Button>
        </footer>
      </form>
    </Modal>
  );
};

const head = (...names: string[]) => names.map((content) => ({ content, sortKey: content }));
const row = (key: string, selected: boolean, select: () => void, cells: Record<string, [ReactNode, string | number]>) => ({
  key,
  className: `clickable ${selected ? "is-selected" : ""}`,
  onClick: select,
  columns: Object.entries(cells).map(([name, [content]], i) => ({
    content: i ? content : <Button appearance="link" className="u-no-margin--bottom u-no-padding--top">{content}</Button>,
    "aria-label": name,
    role: i ? "cell" : "rowheader",
  })),
  sortData: Object.fromEntries(Object.entries(cells).map(([name, [, sort]]) => [name, sort])),
});

export const Dashboard = () => {
  const { hosts, instances, clients, log, hostName } = useStore();
  const relayed = hosts.flatMap((a) => Object.entries(a.paths).filter(([b, p]) => p !== "bezpośrednio" && a.id < +b).map(([b, p]) => `${a.name} ↔ ${hostName(+b)} ${p}`));
  const numbers: [string, number][] = [
    ["Hosty online", hosts.filter((h) => h.online).length],
    ["Działające instancje", instances.filter((i) => i.status === "Działa").length],
    ["Połączeni klienci", clients.filter((c) => c.enabled && c.via).length],
  ];
  return (
    <Page title="Pulpit">
      <div className="cards">
        <div className="stack">
          <Card title="Sieć">
            <dl className="numbers">
              {numbers.map(([k, v]) => (
                <div key={k}>
                  <dt>{k}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
          </Card>
          <Card title="Połączenia między hostami">
            <MainTable responsive
              headers={head("Host", "Rodzaj", "Adres", "Stan")}
              rows={hosts.map((h) => ({ key: h.id, columns: [{ content: h.name }, { content: h.kind }, { content: hostIP(h.id), className: "mono" }, { content: <State kind={h.online ? "ok" : "bad"}>{h.online ? "Online" : "Offline"}</State> }] }))}
            />
            {relayed.length > 0 && (
              <Notification severity="information" title="Połączenie pośrednie" className="u-no-margin--bottom">
                {relayed.join(", ")}. Ruch działa, ale dłuższą drogą.
              </Notification>
            )}
          </Card>
        </div>
        <Card title="Ostatnie zdarzenia">
          {log.slice(0, 5).map((e, i) => (
            <div key={i}>
              <p className="u-no-margin--bottom">{e.text}</p>
              <p className="u-text--muted p-text--small">
                {e.time}, {e.who}
              </p>
            </div>
          ))}
          <Link to="/dziennik">Cały dziennik</Link>
        </Card>
      </div>
    </Page>
  );
};

export const Instances = () => {
  const { instances, hosts, hostName, move } = useStore();
  const [query, setQuery] = useState("");
  const [name, setName] = useState<string>();
  const [target, setTarget] = useState("");
  const picked = instances.find((i) => i.name === name);
  const select = (n?: string) => {
    setName(n);
    setTarget("");
  };
  return (
    <>
      <Page title="Instancje" search={setQuery}>
        <MainTable responsive
          sortable
          headers={head("Nazwa", "Typ", "Adres", "Sieć", "Host", "Stan")}
          rows={instances
            .filter((i) => `${i.name} ${i.ip} ${hostName(i.host)}`.includes(query.trim().toLowerCase()))
            .map((i) => row(i.name, i.name === name, () => select(i.name), { Nazwa: [i.name, i.name], Typ: [i.type, i.type], Adres: [<span className="mono">{i.ip}</span>, i.ip], Sieć: [i.network, i.network], Host: [hostName(i.host), hostName(i.host)], Stan: [instanceState(i.status), i.status] }))}
          emptyStateMsg="Brak pasujących instancji"
        />
      </Page>
      {picked && (
        <Aside title={picked.name} close={() => select()}>
          <Details rows={[["Stan", instanceState(picked.status)], ["Typ", picked.type], ["Projekt", picked.project], ["Host", hostName(picked.host)], ["Adres", <span className="mono">{picked.ip}</span>], ["Sieć", picked.network === "net0" ? "net0 (wspólna)" : "pub0 (izolowana)"]]} />
          <h2 className="p-heading--5">Przenieś na inny host</h2>
          <Select
            label="Host docelowy"
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            options={[{ label: "Wybierz host", value: "", disabled: true }, ...hosts.filter((h) => h.id !== picked.host).map((h) => ({ label: h.name, value: h.id }))]}
            help={`Adres ${picked.ip} zostaje bez zmian.${picked.status === "Działa" ? " Instancja zatrzyma się na czas przenoszenia." : ""}`}
          />
          <Button appearance="positive" disabled={!target || picked.status === "Przenoszenie"} onClick={() => { move(picked.name, +target); setTarget(""); }}>
            {picked.status === "Przenoszenie" ? "Przenoszenie…" : "Przenieś"}
          </Button>
          <h2 className="p-heading--5">Pozostałe ustawienia</h2>
          <p>Tworzenie, konsola i konfiguracja są w Incus webui na hoście {hostName(picked.host)}. W makiecie link nie jest aktywny.</p>
        </Aside>
      )}
    </>
  );
};

const NewClient = ({ close, done }: { close: () => void; done: (c: Client, privateKey: string) => void }) => {
  const { clients } = useStore();
  const [name, setName] = useState("");
  const [group, setGroup] = useState<Client["group"]>("internal");
  const [keepalive, setKeepalive] = useState("25");
  const [error, setError] = useState("");
  const taken = clients.some((c) => c.name === name);
  const bad = name !== "" && !/^[a-z0-9][a-z0-9-]{0,30}$/.test(name);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!name || bad || taken) return;
    try {
      const keys = await newKeys();
      done({ name, group, ip: freeIP(group, clients), keepalive: +keepalive, publicKey: keys.publicKey, seen: "nigdy", enabled: true }, keys.privateKey);
    } catch {
      setError("Ta przeglądarka nie potrafi utworzyć klucza X25519. Zaktualizuj ją albo dodaj klienta w TUI.");
    }
  };
  return (
    <Aside title="Nowy klient" close={close}>
      <form onSubmit={submit}>
        {error && <Notification severity="negative">{error}</Notification>}
        <Input label="Nazwa" type="text" required value={name} onChange={(e) => setName(e.target.value)} error={taken ? "Ta nazwa jest zajęta." : bad ? "Małe litery bez polskich znaków, cyfry i myślniki." : undefined} />
        <Select label="Grupa" value={group} onChange={(e) => setGroup(e.target.value as Client["group"])} options={[{ label: "Wewnętrzna (internal)", value: "internal" }, { label: "Zewnętrzna (external)", value: "external" }]} />
        <Input label="Adres" type="text" disabled value={freeIP(group, clients)} help="Stały i taki sam na każdym hoście." />
        <Select label="Urządzenie" value={keepalive} onChange={(e) => setKeepalive(e.target.value)} options={[{ label: "Komputer (keepalive 5 s)", value: "5" }, { label: "Telefon (keepalive 25 s, oszczędza baterię)", value: "25" }]} />
        <Button type="submit" appearance="positive" disabled={!name || bad || taken}>
          Utwórz klienta
        </Button>
      </form>
    </Aside>
  );
};

const Config = ({ client, privateKey, close }: { client: Client; privateKey: string; close: () => void }) => {
  const { hosts } = useStore();
  const locations = hosts.filter((h) => h.endpoint);
  const [id, setId] = useState(locations[0].id);
  const [qr, setQr] = useState("");
  const host = locations.find((h) => h.id === id)!;
  const text = clientConfig(client, host, privateKey);
  useEffect(() => {
    void QRCode.toDataURL(text, { margin: 1, width: 480 }).then(setQr);
  }, [text]);
  const download = () => {
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    Object.assign(document.createElement("a"), { href: url, download: `${client.name}-${host.name}.conf` }).click();
    URL.revokeObjectURL(url);
  };
  return (
    <Aside title={`Konfiguracja: ${client.name}`} close={close}>
      <Notification severity="caution" title="Pobierz teraz">
        Klucz prywatny jest tylko w tej przeglądarce. Po zamknięciu panelu nie da się go odzyskać.
      </Notification>
      <Select label="Lokalizacja" value={id} onChange={(e) => setId(+e.target.value)} options={locations.map((h) => ({ label: h.name, value: h.id }))} help={`Osobny profil dla każdej lokalizacji, zawsze z adresem ${client.ip}.`} />
      {qr && <img className="qr" src={qr} alt={`Kod QR profilu ${client.name} dla ${host.name}`} />}
      <Button hasIcon onClick={download}>
        <Icon name="download" />
        <span>Pobierz {`${client.name}-${host.name}.conf`}</span>
      </Button>
    </Aside>
  );
};

export const Clients = () => {
  const { clients, setClients, hostName, note } = useStore();
  const [query, setQuery] = useState("");
  const [name, setName] = useState<string>();
  const [adding, setAdding] = useState(false);
  const [fresh, setFresh] = useState<{ client: Client; privateKey: string }>();
  const [removing, setRemoving] = useState(false);
  const picked = clients.find((c) => c.name === name);
  const open = (n?: string, add = false) => {
    setName(n);
    setAdding(add);
    setFresh(undefined);
  };
  const status = (c: Client) => (!c.enabled ? <State kind="off">Wyłączony</State> : c.via ? <State kind="ok">Połączony</State> : <State kind="off">Niepołączony</State>);
  return (
    <>
      <Page
        title="Klienci"
        search={setQuery}
        action={
          <Button appearance="positive" hasIcon onClick={() => open(undefined, true)}>
            <Icon name="plus" />
            <span>Dodaj klienta</span>
          </Button>
        }
      >
        <MainTable responsive
          sortable
          headers={head("Nazwa", "Grupa", "Adres", "Przez host", "Ostatnio", "Stan")}
          rows={clients
            .filter((c) => `${c.name} ${c.ip}`.includes(query.trim().toLowerCase()))
            .map((c) => row(c.name, c.name === name, () => open(c.name), { Nazwa: [c.name, c.name], Grupa: [c.group, c.group], Adres: [<span className="mono">{c.ip}</span>, c.ip], "Przez host": [hostName(c.via), hostName(c.via)], Ostatnio: [c.seen, c.seen], Stan: [status(c), c.via ?? 0] }))}
          emptyStateMsg="Brak pasujących klientów"
        />
      </Page>
      {adding && (
        <NewClient
          close={() => open()}
          done={(client, privateKey) => {
            setClients((l) => [...l, client]);
            setAdding(false);
            setFresh({ client, privateKey });
            note(`Dodano klienta ${client.name} (${client.ip})`);
          }}
        />
      )}
      {fresh && <Config {...fresh} close={() => open()} />}
      {picked && (
        <Aside title={picked.name} close={() => open()}>
          <div className="panel-actions">
            <Button
              onClick={() => {
                setClients((l) => l.map((c) => (c.name === picked.name ? { ...c, enabled: !c.enabled, via: undefined } : c)));
                note(`${picked.enabled ? "Wyłączono" : "Włączono"} klienta ${picked.name}`);
              }}
            >
              {picked.enabled ? "Wyłącz" : "Włącz"}
            </Button>
            <Button appearance="negative" onClick={() => setRemoving(true)}>
              Usuń
            </Button>
          </div>
          <Details rows={[["Stan", status(picked)], ["Grupa", picked.group], ["Adres", <span className="mono">{picked.ip}</span>], ["Przez host", hostName(picked.via)], ["Ostatnio", picked.seen], ["Keepalive", `${picked.keepalive} s`], ["Klucz publiczny", <span className="mono">{picked.publicKey}</span>]]} />
          <p className="u-text--muted">Konfiguracji nie da się pobrać ponownie, bo serwer nie zna klucza prywatnego. Zgubiony profil zastąpisz, dodając klienta od nowa.</p>
        </Aside>
      )}
      {removing && picked && (
        <Modal close={() => setRemoving(false)} title={`Usunąć klienta ${picked.name}?`} buttonRow={
          <>
            <Button onClick={() => setRemoving(false)}>Anuluj</Button>
            <Button appearance="negative" onClick={() => { setClients((l) => l.filter((c) => c !== picked)); setRemoving(false); open(); note(`Usunięto klienta ${picked.name}`); }}>
              Usuń klienta
            </Button>
          </>
        }>
          <p>Urządzenie straci dostęp na wszystkich hostach. Adres {picked.ip} wróci do puli.</p>
        </Modal>
      )}
    </>
  );
};

export const Hosts = () => {
  const { hosts, setHosts, hostName, instances, locked, note } = useStore();
  const [id, setId] = useState<number>();
  const [invite, setInvite] = useState(false);
  const [removing, setRemoving] = useState(false);
  const picked = hosts.find((h) => h.id === id);
  const count = (h: Host) => instances.filter((i) => i.host === h.id).length;
  const online = (h: Host) => <State kind={h.online ? "ok" : "bad"}>{h.online ? "Online" : "Offline"}</State>;
  return (
    <>
      <Page
        title="Hosty"
        action={
          <Button appearance="positive" hasIcon onClick={() => setInvite(true)}>
            <Icon name="plus" />
            <span>Dodaj host</span>
          </Button>
        }
      >
        <MainTable responsive
          sortable
          headers={head("Nazwa", "Rodzaj", "Adres", "Instancje", "Incus", "Stan")}
          rows={hosts.map((h) => row(String(h.id), h.id === id, () => setId(h.id), { Nazwa: [h.name, h.name], Rodzaj: [h.kind, h.kind], Adres: [<span className="mono">{hostIP(h.id)}</span>, h.id], Instancje: [count(h), count(h)], Incus: [h.version, h.version], Stan: [online(h), h.online ? 1 : 0] }))}
        />
      </Page>
      {picked && (
        <Aside title={picked.name} close={() => setId(undefined)}>
          <Details rows={[["Stan", online(picked)], ["Rodzaj", picked.kind], ["Adres w sieci", <span className="mono">{hostIP(picked.id)}</span>], ["Adres publiczny", picked.endpoint ? <span className="mono">{picked.endpoint}</span> : "brak"], ["Blokada", locked ? "włączona" : "wyłączona"], ...Object.entries(picked.paths).filter(([k]) => hosts.some((h) => h.id === +k)).map(([k, v]): [string, ReactNode] => [`Do ${hostName(+k)}`, v])]} />
          <Button appearance="negative" onClick={() => setRemoving(true)} disabled={count(picked) > 0}>
            Usuń z sieci
          </Button>
          {count(picked) > 0 && <p className="u-text--muted">Najpierw przenieś lub usuń instancje z tego hosta ({count(picked)}).</p>}
        </Aside>
      )}
      {invite && (
        <Modal close={() => setInvite(false)} title="Dodaj host" buttonRow={<Button onClick={() => setInvite(false)}>Zamknij</Button>}>
          <p>Uruchom na nowym hoście polecenie z jednorazowym zaproszeniem ważnym godzinę:</p>
          <pre className="p-code-snippet__block">sudo {brand.command} join PRZYKŁADOWE-ZAPROSZENIE --name nowy-host</pre>
          <p>Host musi mieć dostęp do internetu. Otwarty port UDP 51820 jest potrzebny tylko na hostach publicznych.</p>
        </Modal>
      )}
      {removing && picked && (
        <Danger title={`Usunąć host ${picked.name}?`} text="Host natychmiast straci połączenie z siecią. Ponowne dołączenie wymaga nowego zaproszenia." action="Usuń host" close={() => setRemoving(false)} run={() => { setHosts((l) => l.filter((h) => h !== picked)); setId(undefined); note(`Usunięto host ${picked.name}`); }} />
      )}
    </>
  );
};

export const Log = () => {
  const { log } = useStore();
  const [query, setQuery] = useState("");
  return (
    <Page title="Dziennik" search={setQuery}>
      <MainTable responsive
        headers={head("Czas", "Kto", "Zdarzenie", "Wynik")}
        rows={log
          .filter((e) => `${e.time} ${e.who} ${e.text}`.toLowerCase().includes(query.trim().toLowerCase()))
          .map((e, i) => ({ key: i, columns: [{ content: e.time }, { content: e.who }, { content: e.text }, { content: <State kind={e.ok ? "ok" : "bad"}>{e.ok ? "Wykonano" : "Odrzucono"}</State> }] }))}
        emptyStateMsg="Brak pasujących zdarzeń"
      />
    </Page>
  );
};

export const Settings = () => {
  const { locked, setLocked, note } = useStore();
  const [confirm, setConfirm] = useState(false);
  const oidc: [string, string, string][] = [
    ["issuer", "Adres dostawcy (issuer)", "https://login.example.com"],
    ["client", "Client ID", "panel"],
    ["subject", "Dozwolone konto (sub)", "przykladowe-id-konta"],
  ];
  return (
    <Page title="Ustawienia">
      <section className="setting">
        <h2 className="p-heading--5">Logowanie przez OIDC</h2>
        <p>Wejdzie tylko podane konto, nawet jeśli dostawca zna też inne osoby.</p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            note("Zapisano ustawienia OIDC");
          }}
        >
          {oidc.map(([key, label, value]) => (
            <Input key={key} label={label} type="text" defaultValue={value} required />
          ))}
          <Button type="submit">Zapisz</Button>
        </form>
      </section>
      <section className="setting">
        <h2 className="p-heading--5">Certyfikaty</h2>
        <p>Działają także wtedy, gdy dostawca OIDC jest niedostępny. Ten sam certyfikat otwiera Incus webui na każdym hoście.</p>
        <MainTable responsive headers={head("Urządzenie", "Dodano", "Ostatnie użycie")} rows={[{ columns: [{ content: "macbook" }, { content: "2026-12-20" }, { content: "2026-12-26" }] }]} />
      </section>
      <section className="setting">
        <h2 className="p-heading--5">Blokada portów</h2>
        <p>
          Zamyka od strony internetu wszystko poza WireGuardem. Jeśli po włączeniu nie potwierdzisz dostępu w ciągu 2 minut, blokada sama się cofnie. Teraz: <strong>{locked ? "włączona" : "wyłączona"}</strong>.
        </p>
        <Button hasIcon onClick={() => setConfirm(true)}>
          <Icon name={locked ? "unlocked" : "locked"} />
          <span>{locked ? "Wyłącz blokadę" : "Włącz blokadę"}</span>
        </Button>
      </section>
      <section className="setting">
        <h2 className="p-heading--5">Wygląd</h2>
        <ThemeSwitcher />
      </section>
      {confirm && (
        <Danger
          title={locked ? "Wyłączyć blokadę?" : "Włączyć blokadę?"}
          text={locked ? "Porty hostów znów będą dostępne z internetu, w tym SSH." : "SSH i Incus webui będą dostępne tylko przez WireGuard."}
          action={locked ? "Wyłącz" : "Włącz"}
          close={() => setConfirm(false)}
          run={() => {
            setLocked(!locked);
            note(locked ? "Wyłączono blokadę portów" : "Włączono blokadę portów");
          }}
        />
      )}
    </Page>
  );
};
