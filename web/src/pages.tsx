// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Card, Input, MainTable, Modal, Notification, Select, ThemeSwitcher } from "@canonical/react-components";
import QRCode from "qrcode";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { brand } from "./brand";
import { type Client, clientConfig, clientLabel, domainRE, freeIP, type Host, hostIP, type Instance, isIPv4, labelHelp, labelRE, newKeys, profileName, splitList } from "./data";
import { Wall } from "./firewall";
import { Icon } from "./Icon";
import { userGroups } from "./policy";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const instanceState = (s: Instance["status"]) => <State kind={s === "Działa" ? "ok" : s === "Przenoszenie" ? "warn" : "off"}>{s}</State>;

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

const noPublicHost = "Żaden host nie ma adresu publicznego, więc klient nie miałby z czym się połączyć.";
const keyError = "Ta przeglądarka nie potrafi utworzyć klucza X25519. Zaktualizuj ją albo użyj TUI.";

const NewClient = ({ close, done }: { close: () => void; done: (c: Client, privateKey: string) => void }) => {
  const { clients, blockedIPs, policy } = useStore();
  const [user, setUser] = useState("");
  const [name, setName] = useState("");
  const [type, setType] = useState<Client["type"]>("wewnętrzny");
  const [keepalive, setKeepalive] = useState("5");
  const [error, setError] = useState("");
  const ip = freeIP(type, [...clients.map((c) => c.ip), ...blockedIPs]);
  const taken = clients.some((c) => c.name === name && c.user === user);
  const labelError = (s: string) => (s && !labelRE.test(s) ? labelHelp : undefined);
  const valid = labelRE.test(user) && labelRE.test(name) && !taken;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!valid) return;
    try {
      const keys = await newKeys();
      done({ user, name, type, ip, keepalive: +keepalive, publicKey: keys.publicKey, seen: "nigdy", enabled: true }, keys.privateKey);
    } catch {
      setError(keyError);
    }
  };
  return (
    <Aside title="Nowy klient" close={close}>
      <form onSubmit={submit}>
        {error && <Notification severity="negative">{error}</Notification>}
        <Input label="Użytkownik" type="text" required value={user} onChange={(e) => setUser(e.target.value)} help={labelRE.test(user) && !userGroups(policy, user).length ? `Użytkownik ${user} nie ma grup, więc urządzenie nie będzie miało dostępu. Nadasz je na stronie Dostęp.` : "Właściciel urządzenia. Dostęp wynika z jego grup."} error={labelError(user)} />
        <Input label="Nazwa" type="text" required value={name} onChange={(e) => setName(e.target.value)} error={taken ? `Klient ${user}/${name} już istnieje.` : labelError(name)} />
        <Select label="Typ" value={type} onChange={(e) => setType(e.target.value as Client["type"])} help="Decyduje tylko o puli adresów, nie o dostępie." options={[{ label: "Wewnętrzny", value: "wewnętrzny" }, { label: "Zewnętrzny", value: "zewnętrzny" }]} />
        <Input label="Adres" type="text" disabled value={ip} help="Stały i taki sam na każdym hoście." />
        <Select label="Urządzenie" value={keepalive} onChange={(e) => setKeepalive(e.target.value)} options={[{ label: "Komputer (keepalive 5 s)", value: "5" }, { label: "Telefon (keepalive 25 s, oszczędza baterię)", value: "25" }]} />
        <Button type="submit" appearance="positive" disabled={!valid}>
          Utwórz klienta
        </Button>
      </form>
    </Aside>
  );
};

const Config = ({ client, privateKey, close }: { client: Client; privateKey: string; close: () => void }) => {
  const { hosts, dns } = useStore();
  const locations = hosts.filter((h) => h.endpoint);
  const [id, setId] = useState(locations[0].id);
  const [qr, setQr] = useState("");
  const host = locations.find((h) => h.id === id)!;
  const text = clientConfig(client, host, dns, privateKey);
  const file = profileName(host);
  useEffect(() => {
    void QRCode.toDataURL(text, { margin: 1, width: 480 }).then(setQr);
  }, [text]);
  const download = () => {
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    Object.assign(document.createElement("a"), { href: url, download: file }).click();
    URL.revokeObjectURL(url);
  };
  return (
    <Aside title={`Konfiguracja: ${clientLabel(client)}`} close={close}>
      <Notification severity="caution" title="Pobierz teraz">
        Klucz prywatny jest tylko w tej przeglądarce. Po zamknięciu panelu nie da się go odzyskać.
      </Notification>
      <Select label="Lokalizacja" value={id} onChange={(e) => setId(+e.target.value)} options={locations.map((h) => ({ label: h.name, value: h.id }))} help={`Osobny profil dla każdej lokalizacji, zawsze z adresem ${client.ip}.`} />
      {qr && <img className="qr" src={qr} alt={`Kod QR profilu ${clientLabel(client)} dla ${host.name}`} />}
      <Button hasIcon onClick={download}>
        <Icon name="download" />
        <span>Pobierz {file}</span>
      </Button>
    </Aside>
  );
};

export const Clients = () => {
  const { hosts, clients, setClients, removeClient, policy, hostName, note } = useStore();
  const [query, setQuery] = useState("");
  const [ip, setIP] = useState<string>();
  const [adding, setAdding] = useState(false);
  const [fresh, setFresh] = useState<{ client: Client; privateKey: string }>();
  const [removing, setRemoving] = useState(false);
  const [rekeying, setRekeying] = useState(false);
  const [error, setError] = useState("");
  const picked = clients.find((c) => c.ip === ip);
  const reachable = hosts.some((h) => h.endpoint);
  const open = (ip?: string, add = false) => {
    setIP(ip);
    setAdding(add);
    setFresh(undefined);
  };
  const rekey = async (c: Client) => {
    try {
      const { privateKey, publicKey } = await newKeys();
      const client: Client = { ...c, publicKey, via: undefined, seen: "nigdy" };
      setClients((l) => l.map((o) => (o.ip === c.ip ? client : o)));
      setRekeying(false);
      open();
      setFresh({ client, privateKey });
      note(`Wydano nowy klucz klientowi ${clientLabel(c)}`);
    } catch {
      setError(keyError);
    }
  };
  const status = (c: Client) => (!c.enabled ? <State kind="off">Wyłączony</State> : c.via ? <State kind="ok">Połączony</State> : <State kind="off">Niepołączony</State>);
  const access = (c: Client) =>
    userGroups(policy, c.user).join(", ") || (
      <State kind="bad">
        <Link to="/dostep" state={{ user: c.user }} onClick={(e) => e.stopPropagation()} aria-label={`Brak dostępu, nadaj grupy użytkownikowi ${c.user}`}>
          Brak dostępu
        </Link>
      </State>
    );
  return (
    <>
      <Page
        title="Klienci"
        search={setQuery}
        action={
          <Button appearance="positive" hasIcon disabled={!reachable} onClick={() => open(undefined, true)}>
            <Icon name="plus" />
            <span>Dodaj klienta</span>
          </Button>
        }
      >
        {!reachable && <Notification severity="caution">{noPublicHost}</Notification>}
        <MainTable responsive
          sortable
          headers={head("Nazwa", "Użytkownik", "Dostęp", "Typ", "Adres", "Przez host", "Ostatnio", "Stan")}
          rows={clients
            .filter((c) => `${clientLabel(c)} ${c.ip}`.includes(query.trim().toLowerCase()))
            .map((c) => row(c.ip, c.ip === ip, () => open(c.ip), { Nazwa: [c.name, c.name], Użytkownik: [c.user, c.user], Dostęp: [access(c), userGroups(policy, c.user).join()], Typ: [c.type, c.type], Adres: [<span className="mono">{c.ip}</span>, c.ip], "Przez host": [hostName(c.via), hostName(c.via)], Ostatnio: [c.seen, c.seen], Stan: [status(c), c.via ?? 0] }))}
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
            note(`Dodano klienta ${clientLabel(client)} (${client.ip})`);
          }}
        />
      )}
      {fresh && <Config {...fresh} close={() => open()} />}
      {picked && (
        <Aside title={clientLabel(picked)} close={() => open()}>
          <div className="panel-actions">
            <Button
              onClick={() => {
                setClients((l) => l.map((c) => (c.ip === picked.ip ? { ...c, enabled: !c.enabled, via: undefined } : c)));
                note(`${picked.enabled ? "Wyłączono" : "Włączono"} klienta ${clientLabel(picked)}`);
              }}
            >
              {picked.enabled ? "Wyłącz" : "Włącz"}
            </Button>
            <Button disabled={!reachable} onClick={() => { setError(""); setRekeying(true); }}>Nowy klucz</Button>
            <Button appearance="negative" onClick={() => setRemoving(true)}>
              Usuń
            </Button>
          </div>
          {!reachable && <p className="u-text--muted">{noPublicHost}</p>}
          <Details rows={[["Stan", status(picked)], ["Użytkownik", picked.user], ["Dostęp", access(picked)], ["Typ", picked.type], ["Adres", <span className="mono">{picked.ip}</span>], ["Przez host", hostName(picked.via)], ["Ostatnio", picked.seen], ["Keepalive", `${picked.keepalive} s`], ["Klucz publiczny", <span className="mono">{picked.publicKey}</span>]]} />
          <p className="u-text--muted">Konfiguracji nie da się pobrać ponownie, bo serwer nie zna klucza prywatnego. Zgubiony profil zastąpisz, wydając nowy klucz.</p>
        </Aside>
      )}
      {rekeying && picked && (
        <Modal close={() => setRekeying(false)} title={`Wydać nowy klucz dla ${clientLabel(picked)}?`} buttonRow={
          <>
            <Button onClick={() => setRekeying(false)}>Anuluj</Button>
            <Button appearance="negative" onClick={() => void rekey(picked)}>
              Wydaj nowy klucz
            </Button>
          </>
        }>
          {error && <Notification severity="negative">{error}</Notification>}
          <p>Dotychczasowe profile przestaną działać na wszystkich hostach. Adres {picked.ip} zostaje bez zmian.</p>
        </Modal>
      )}
      {removing && picked && (
        <Modal close={() => setRemoving(false)} title={`Usunąć klienta ${clientLabel(picked)}?`} buttonRow={
          <>
            <Button onClick={() => setRemoving(false)}>Anuluj</Button>
            <Button appearance="negative" onClick={() => { removeClient(picked); setRemoving(false); open(); }}>
              Usuń klienta
            </Button>
          </>
        }>
          <p>Urządzenie straci dostęp na wszystkich hostach. Adres {picked.ip} pozostanie zablokowany przez 30 dni, żeby stare urządzenie nie mogło wrócić.</p>
        </Modal>
      )}
    </>
  );
};

export const Hosts = () => {
  const { hosts, removeHost, hostName, instances } = useStore();
  const [id, setId] = useState<number>();
  const [invite, setInvite] = useState(false);
  const [removing, setRemoving] = useState(false);
  const picked = hosts.find((h) => h.id === id);
  const lastPublic = !!picked?.endpoint && hosts.filter((h) => h.endpoint).length === 1;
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
          <Details rows={[["Stan", online(picked)], ["Rodzaj", picked.kind], ["Adres w sieci", <span className="mono">{hostIP(picked.id)}</span>], ["Adres publiczny", picked.endpoint ? <span className="mono">{picked.endpoint}</span> : "brak"], ["Zapora", <Wall host={picked} />], ...Object.entries(picked.paths).filter(([k]) => hosts.some((h) => h.id === +k)).map(([k, v]): [string, ReactNode] => [`Do ${hostName(+k)}`, v])]} />
          <Button appearance="negative" onClick={() => setRemoving(true)} disabled={lastPublic || count(picked) > 0}>
            Usuń z sieci
          </Button>
          {lastPublic && <p className="u-text--muted">To jedyny host publiczny; bez niego sieć się rozpadnie.</p>}
          {count(picked) > 0 && !lastPublic && <p className="u-text--muted">Najpierw przenieś lub usuń instancje z tego hosta ({count(picked)}).</p>}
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
        <Danger title={`Usunąć host ${picked.name}?`} text="Host natychmiast straci połączenie z siecią. Ponowne dołączenie wymaga nowego zaproszenia." action="Usuń host" close={() => setRemoving(false)} run={() => { removeHost(picked); setId(undefined); }} />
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

const DnsSettings = () => {
  const { dns, setDns, note } = useStore();
  const [servers, setServers] = useState(dns.servers.join(", "));
  const [search, setSearch] = useState(dns.search.join(", "));
  const [tried, setTried] = useState(false);
  const badServer = splitList(servers).find((s) => !isIPv4(s));
  const badDomain = splitList(search).find((s) => !domainRE.test(s));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (badServer || badDomain) return;
    setDns({ servers: splitList(servers), search: splitList(search) });
    note("Zapisano DNS dla klientów");
  };
  return (
    <section className="setting">
      <h2 className="p-heading--5">DNS dla klientów</h2>
      <p>Ustawienia trafiają do nowych profili. W już wydanych trzeba zmienić linię DNS ręcznie.</p>
      <form onSubmit={submit}>
        <Input label="Serwery DNS" type="text" value={servers} onChange={(e) => setServers(e.target.value)} help="Adresy IPv4 po przecinku. Puste pole: profil nie zmienia DNS urządzenia." error={tried && badServer && `${badServer} nie jest adresem IPv4.`} />
        <Input label="Domeny wyszukiwania" type="text" value={search} onChange={(e) => setSearch(e.target.value)} help="Po przecinku. Działają tylko razem z serwerami DNS." error={tried && badDomain && `Nieprawidłowa domena: ${badDomain}.`} />
        <Button type="submit">Zapisz</Button>
      </form>
    </section>
  );
};

export const Settings = () => {
  const { note } = useStore();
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
      <DnsSettings />
      <section className="setting">
        <h2 className="p-heading--5">Wygląd</h2>
        <ThemeSwitcher />
      </section>
    </Page>
  );
};
