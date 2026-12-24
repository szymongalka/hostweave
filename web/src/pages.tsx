// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Card, Input, MainTable, Modal, Notification, Select, ThemeSwitcher, useToastNotification } from "@canonical/react-components";
import QRCode from "qrcode";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import type { Client, ClientReq, Host, Job } from "./api";
import { brand } from "./brand";
import { Wall } from "./firewall";
import { Icon } from "./Icon";
import { ago, clientConfig, clientLabel, clientList, clientState, clientType, hostIP, instanceJobs, instanceRows, labelHelp, newKeys, path, profileName, type Row, splitList, stale, userGroups, webui } from "./model";
import { useStore } from "./store";
import { Aside, Danger, Details, head, Page, row, State } from "./ui";

const statusText: Record<string, string> = { Running: "Działa", Stopped: "Zatrzymana", Frozen: "Wstrzymana", Error: "Błąd" };
const typeText: Record<string, string> = { container: "Kontener", "virtual-machine": "VM" };

const hostKind = (h: Host) => (h.Endpoint ? "publiczny" : "za NAT");
const Online = ({ host }: { host: Host }) => (stale(useStore().view, host.ID) ? <State kind="bad">Offline</State> : <State kind="ok">Online</State>);
const Webui = ({ host }: { host: number }) => (
  <a href={webui(host)} target="_blank" rel="noreferrer">
    Otwórz Incus webui
  </a>
);

export const Dashboard = () => {
  const { view, hosts, now, hostName } = useStore();
  const online = hosts.filter((h) => !stale(view, h.ID));
  const relayed = online.flatMap((a) => online.filter((b) => a.ID < b.ID && path(view, a.ID, b.ID) !== "bezpośrednio").map((b) => `${a.Name} ↔ ${b.Name}: ${path(view, a.ID, b.ID)}`));
  const errors = hosts.flatMap((h) => (view.Status[h.ID]?.Errors ?? []).map((text) => ({ host: h.Name, text })));
  const jobs = hosts.flatMap((h) => (view.Status[h.ID]?.Jobs ?? []).map((job) => ({ host: h.ID, job }))).sort((a, b) => b.job.Started - a.job.Started);
  const jobState = (host: number, j: Job) => (j.Error ? <State kind="bad">Błąd</State> : j.Done ? <State kind="ok">Gotowe</State> : stale(view, host) ? <State kind="warn">Nieznany</State> : <State kind="warn">W toku</State>);
  const numbers: [string, number][] = [
    ["Hosty online", online.length],
    ["Działające instancje", instanceRows(view).filter((i) => i.Status === "Running" && !stale(view, i.host)).length],
    ["Połączeni klienci", clientList(view).filter((c) => clientState(view, c, now).state === "Połączony").length],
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
            <MainTable
              responsive
              headers={head("Host", "Rodzaj", "Adres", "Stan")}
              rows={hosts.map((h) => ({ key: h.ID, columns: [{ content: h.Name }, { content: hostKind(h) }, { content: hostIP(h.ID), className: "mono" }, { content: <Online host={h} /> }] }))}
            />
            {relayed.length > 0 && (
              <Notification severity="information" title="Brak bezpośredniego połączenia" className="u-no-margin--bottom">
                {relayed.join(", ")}.
              </Notification>
            )}
          </Card>
        </div>
        <Card title="Błędy i przenoszenie">
          {errors.map((e) => (
            <Notification key={`${e.host} ${e.text}`} severity="negative" title={e.host} className="wrap">
              {e.text}
            </Notification>
          ))}
          {jobs.map(({ host, job }) => (
            <div key={job.ID}>
              <p className="u-no-margin--bottom wrap">{job.Text}</p>
              <p className="u-text--muted p-text--small">
                {jobState(host, job)}, {ago(job.Started, now)}, z hosta {hostName(host)}
              </p>
            </div>
          ))}
          {!errors.length && !jobs.length && <p className="u-text--muted">Brak błędów i zadań z ostatniej godziny.</p>}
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
  const instances = instanceRows(view);
  // Po przeniesieniu panel pokazuje tę samą instancję na nowym hoście.
  const picked = selected && (instances.find((i) => i.key === selected.key) ?? instances.find((i) => i.host === +target && i.Name === selected.Name && i.Project === selected.Project));
  const job = picked && instanceJobs(view, picked).at(-1);
  const moving = !!job && !job.Done;
  const select = (i?: Row) => {
    setSelected(i);
    setTarget("");
  };
  const ips = (i: Row) => (i.Nics ?? []).map((n) => n.IP).filter(Boolean).join(", ") || "—";
  const networks = (i: Row) => [...new Set((i.Nics ?? []).map((n) => n.Network))].join(", ") || "poza wspólną siecią";
  const status = (i: Row) => {
    if (stale(view, i.host)) return <State kind="warn">Nieznany</State>;
    if (instanceJobs(view, i).some((j) => !j.Done)) return <State kind="warn">Przenoszenie</State>;
    return <State kind={i.Status === "Running" ? "ok" : i.Status === "Error" ? "bad" : "off"}>{statusText[i.Status] ?? i.Status}</State>;
  };
  const label = (i: Row) => (i.Project === "default" ? i.Name : `${i.Project}/${i.Name}`);
  const type = (i: Row) => typeText[i.Type] ?? i.Type;
  return (
    <>
      <Page title="Instancje" search={setQuery}>
        <MainTable
          responsive
          sortable
          headers={head("Nazwa", "Typ", "Adres", "Sieć", "Host", "Stan")}
          rows={instances
            .filter((i) => `${i.Name} ${i.Project} ${ips(i)} ${hostName(i.host)}`.toLowerCase().includes(query.trim().toLowerCase()))
            .map((i) => row(i.key, i.key === picked?.key, () => select(i), { Nazwa: [label(i), label(i)], Typ: [type(i), type(i)], Adres: [<span className="mono">{ips(i)}</span>, ips(i)], Sieć: [networks(i), networks(i)], Host: [hostName(i.host), hostName(i.host)], Stan: [status(i), i.Status] }))}
          emptyStateMsg="Brak pasujących instancji"
        />
      </Page>
      {picked && (
        <Aside title={picked.Name} close={() => select()}>
          <Details rows={[["Stan", status(picked)], ["Typ", type(picked)], ["Projekt", picked.Project], ["Host", hostName(picked.host)], ["Adres", <span className="mono">{ips(picked)}</span>], ["Sieć", networks(picked)]]} />
          {picked.Nics?.some((n) => n.Current && n.Current !== n.IP) && <Notification severity="caution">Instancja użyje nowego adresu po ponownym uruchomieniu.</Notification>}
          <h2 className="p-heading--5">Przenieś na inny host</h2>
          {job && (moving || job.Error) && (
            <Notification severity={job.Error ? "negative" : "information"} className="wrap">
              {job.Text}
            </Notification>
          )}
          <Select
            label="Host docelowy"
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            options={[{ label: "Wybierz host", value: "", disabled: true }, ...hosts.filter((h) => h.ID !== picked.host).map((h) => ({ label: h.Name, value: h.ID }))]}
            help={`Adres zostaje bez zmian.${picked.Status === "Running" ? " Instancja zatrzyma się na czas przenoszenia." : ""}`}
          />
          <Button
            appearance="positive"
            disabled={!target || moving || busy}
            onClick={() => {
              void move({ Name: picked.Name, Project: picked.Project, From: picked.host, To: +target }, `Rozpoczęto przenoszenie ${picked.Name} na ${hostName(+target)}`);
              setTarget("");
            }}
          >
            {moving ? "Przenoszenie…" : "Przenieś"}
          </Button>
          <h2 className="p-heading--5">Pozostałe ustawienia</h2>
          <p>
            Tworzenie, konsola i konfiguracja są w webui Incusa na hoście {hostName(picked.host)}. <Webui host={picked.host} />
          </p>
        </Aside>
      )}
    </>
  );
};

const noPublicHost = "Żaden host nie ma adresu publicznego, więc klient nie miałby z czym się połączyć.";

type Issue = (req: ClientReq, done: string) => Promise<void>;

const NewClient = ({ close, issue }: { close: () => void; issue: Issue }) => {
  const { policy, busy } = useStore();
  const [user, setUser] = useState("");
  const [name, setName] = useState("");
  const [type, setType] = useState("wewnętrzny");
  const [keepalive, setKeepalive] = useState("5");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void issue({ Action: "add", User: user, Name: name, External: type === "zewnętrzny", Keepalive: +keepalive }, `Dodano klienta ${user}/${name}`);
  };
  return (
    <Aside title="Nowy klient" close={close}>
      <form onSubmit={submit}>
        <Input label="Użytkownik" type="text" required value={user} onChange={(e) => setUser(e.target.value)} help={user && !userGroups(policy, user).length ? `Użytkownik ${user} nie ma grup, więc urządzenie nie będzie miało dostępu. Nadasz je na stronie Dostęp.` : "Właściciel urządzenia. Dostęp wynika z jego grup."} />
        <Input label="Nazwa" type="text" required value={name} onChange={(e) => setName(e.target.value)} help={labelHelp} />
        <Select label="Typ" value={type} onChange={(e) => setType(e.target.value)} help="Decyduje tylko o puli adresów, nie o dostępie." options={[{ label: "Wewnętrzny", value: "wewnętrzny" }, { label: "Zewnętrzny", value: "zewnętrzny" }]} />
        <Select label="Urządzenie" value={keepalive} onChange={(e) => setKeepalive(e.target.value)} options={[{ label: "Komputer (keepalive 5 s)", value: "5" }, { label: "Telefon (keepalive 25 s, oszczędza baterię)", value: "25" }]} />
        <Button type="submit" appearance="positive" disabled={busy}>
          Utwórz klienta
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
  const download = (file: string) => {
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    Object.assign(document.createElement("a"), { href: url, download: file }).click();
    setTimeout(() => URL.revokeObjectURL(url), 1000); // Safari pobiera plik dopiero po chwili
  };
  return (
    <Aside title={`Konfiguracja: ${clientLabel(client)}`} close={close}>
      <Notification severity="caution" title="Pobierz teraz">
        Klucz prywatny jest tylko w tej przeglądarce. Po zamknięciu panelu nie da się go odzyskać.
      </Notification>
      {host ? (
        <>
          <Select label="Lokalizacja" value={host.ID} onChange={(e) => setId(+e.target.value)} options={locations.map((h) => ({ label: h.Name, value: h.ID }))} help={`Osobny profil dla każdej lokalizacji, zawsze z adresem ${client.IP}.`} />
          {qr && <img className="qr" src={qr} alt={`Kod QR profilu ${clientLabel(client)} dla ${host.Name}`} />}
          <Button hasIcon onClick={() => download(profileName(host))}>
            <Icon name="download" />
            <span>Pobierz {profileName(host)}</span>
          </Button>
        </>
      ) : (
        <p>{noPublicHost}</p>
      )}
    </Aside>
  );
};

const stateKind = { Połączony: "ok", Nieznany: "warn", Niepołączony: "off", Wyłączony: "off" } as const;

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
  };
  // Agent dostaje tylko klucz publiczny.
  const issue: Issue = async (req, done) => {
    const keys = await newKeys().catch(() => undefined);
    if (!keys) {
      toast.failure("Nie udało się", new Error("Ta przeglądarka nie potrafi utworzyć klucza X25519. Zaktualizuj ją albo użyj TUI."));
      return;
    }
    const client = await send<Client>("client", { ...req, PubKey: keys.publicKey }, done);
    if (!client) return;
    open();
    setFresh({ client, privateKey: keys.privateKey });
  };
  const status = (c: (typeof clients)[number]) => <State kind={stateKind[c.state as keyof typeof stateKind]}>{c.state}</State>;
  const access = (c: Client) =>
    userGroups(policy, c.User).join(", ") || (
      <State kind="bad">
        <Link to="/dostep" state={{ user: c.User }} onClick={(e) => e.stopPropagation()} aria-label={`Brak dostępu, nadaj grupy użytkownikowi ${c.User}`}>
          Brak dostępu
        </Link>
      </State>
    );
  const remove = async (c: Client) => {
    if (await send("client", { Action: "remove", IP: c.IP }, `Usunięto klienta ${clientLabel(c)}`)) open();
  };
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
        <MainTable
          responsive
          sortable
          headers={head("Nazwa", "Użytkownik", "Dostęp", "Typ", "Adres", "Przez host", "Ostatnio", "Stan")}
          rows={clients
            .filter((c) => `${clientLabel(c)} ${c.IP}`.includes(query.trim().toLowerCase()))
            .map((c) => row(c.IP, c.IP === ip, () => open(c.IP), { Nazwa: [c.Name, c.Name], Użytkownik: [c.User, c.User], Dostęp: [access(c), userGroups(policy, c.User).join()], Typ: [clientType(c), clientType(c)], Adres: [<span className="mono">{c.IP}</span>, c.IP], "Przez host": [hostName(c.via), hostName(c.via)], Ostatnio: [ago(c.seen, now), c.seen], Stan: [status(c), c.state] }))}
          emptyStateMsg="Brak pasujących klientów"
        />
      </Page>
      {adding && <NewClient close={() => open()} issue={issue} />}
      {fresh && <Config {...fresh} close={() => open()} />}
      {picked && (
        <Aside title={clientLabel(picked)} close={() => open()}>
          <div className="panel-actions">
            <Button disabled={busy} onClick={() => void send("client", { Action: picked.Disabled ? "enable" : "disable", IP: picked.IP }, `${picked.Disabled ? "Włączono" : "Wyłączono"} klienta ${clientLabel(picked)}`)}>
              {picked.Disabled ? "Włącz" : "Wyłącz"}
            </Button>
            <Button disabled={busy || !reachable} onClick={() => setAsking("rekey")}>
              Nowy klucz
            </Button>
            <Button appearance="negative" disabled={busy} onClick={() => setAsking("remove")}>
              Usuń
            </Button>
          </div>
          {!reachable && <p className="u-text--muted">{noPublicHost}</p>}
          <Details rows={[["Stan", status(picked)], ["Użytkownik", picked.User], ["Dostęp", access(picked)], ["Typ", clientType(picked)], ["Adres", <span className="mono">{picked.IP}</span>], ["Przez host", hostName(picked.via)], ["Ostatnio", ago(picked.seen, now)], ["Keepalive", `${picked.Keepalive} s`], ["Klucz publiczny", <span className="mono">{picked.PubKey}</span>]]} />
          <p className="u-text--muted">Konfiguracji nie da się pobrać ponownie, bo serwer nie zna klucza prywatnego. Zgubiony profil zastąpisz, wydając nowy klucz.</p>
        </Aside>
      )}
      {picked && asking === "rekey" && (
        <Danger title={`Wydać nowy klucz dla ${clientLabel(picked)}?`} action="Wydaj nowy klucz" close={() => setAsking(undefined)} run={() => void issue({ Action: "rekey", IP: picked.IP }, `Wydano nowy klucz klientowi ${clientLabel(picked)}`)}>
          <p>Dotychczasowe profile przestaną działać na wszystkich hostach. Adres {picked.IP} zostaje bez zmian.</p>
        </Danger>
      )}
      {picked && asking === "remove" && (
        <Danger title={`Usunąć klienta ${clientLabel(picked)}?`} action="Usuń klienta" close={() => setAsking(undefined)} run={() => void remove(picked)}>
          <p>Urządzenie straci dostęp na wszystkich hostach. Adres {picked.IP} pozostanie zablokowany, żeby stare urządzenie nie mogło wrócić.</p>
        </Danger>
      )}
    </>
  );
};

export const Hosts = () => {
  const { view, hosts, send, busy } = useStore();
  const [id, setId] = useState<number>();
  const [token, setToken] = useState("");
  const [removing, setRemoving] = useState(false);
  const picked = hosts.find((h) => h.ID === id);
  const self = picked?.ID === view.Self;
  const lastPublic = !!picked?.Endpoint && hosts.filter((h) => h.Endpoint).length === 1;
  const count = (h: Host) => view.Status[h.ID]?.Instances?.length ?? 0;
  const invite = async () => setToken((await send<{ Token: string }>("invite", null, "Utworzono zaproszenie"))?.Token ?? "");
  const remove = async (h: Host) => {
    if (await send("remove", h.ID, `Usunięto host ${h.Name}`)) setId(undefined);
  };
  return (
    <>
      <Page
        title="Hosty"
        action={
          <Button appearance="positive" hasIcon disabled={busy} onClick={() => void invite()}>
            <Icon name="plus" />
            <span>Dodaj host</span>
          </Button>
        }
      >
        <MainTable
          responsive
          sortable
          headers={head("Nazwa", "Rodzaj", "Adres", "Instancje", "Wersja", "Stan")}
          rows={hosts.map((h) => row(String(h.ID), h.ID === id, () => setId(h.ID), { Nazwa: [h.Name, h.Name], Rodzaj: [hostKind(h), hostKind(h)], Adres: [<span className="mono">{hostIP(h.ID)}</span>, h.ID], Instancje: [count(h), count(h)], Wersja: [view.Status[h.ID]?.Version || "—", view.Status[h.ID]?.Version], Stan: [<Online host={h} />, stale(view, h.ID) ? 0 : 1] }))}
        />
      </Page>
      {picked && (
        <Aside title={picked.Name} close={() => setId(undefined)}>
          <Details rows={[["Stan", <Online host={picked} />], ["Rodzaj", hostKind(picked)], ["Adres w sieci", <span className="mono">{hostIP(picked.ID)}</span>], ["Adres publiczny", picked.Endpoint ? <span className="mono">{picked.Endpoint}</span> : "brak"], ["Zapora", <Wall host={picked} />], ["Incus", <Webui host={picked.ID} />], ...hosts.filter((h) => h.ID !== picked.ID).map((h): [string, ReactNode] => [`Do ${h.Name}`, stale(view, picked.ID) ? "—" : path(view, picked.ID, h.ID)])]} />
          <Button appearance="negative" onClick={() => setRemoving(true)} disabled={busy || self || lastPublic}>
            Usuń z sieci
          </Button>
          {self ? <p className="u-text--muted">Na tym hoście działa panel. Usuniesz go tylko z innego hosta.</p> : lastPublic && <p className="u-text--muted">To jedyny host publiczny; bez niego sieć się rozpadnie.</p>}
        </Aside>
      )}
      {token && (
        <Modal close={() => setToken("")} title="Dodaj host" buttonRow={<Button onClick={() => setToken("")}>Zamknij</Button>}>
          <p>Uruchom na nowym hoście polecenie z jednorazowym zaproszeniem ważnym godzinę:</p>
          <pre className="p-code-snippet__block wrap">
            sudo {brand.command} join {token} --name nowy-host
          </pre>
          <p>Host musi mieć dostęp do internetu. Na hoście publicznym dodaj --endpoint z jego adresem IP i otwórz porty UDP 51820 i 51821.</p>
        </Modal>
      )}
      {removing && picked && (
        <Danger title={`Usunąć host ${picked.Name}?`} action="Usuń host" close={() => setRemoving(false)} run={() => void remove(picked)}>
          <p>Host straci połączenie z siecią. Ponowne dołączenie wymaga nowego zaproszenia.</p>
          {count(picked) > 0 && <p>Jego instancje ({count(picked)}) stracą łączność z resztą, a ich adresy zostaną zwolnione.</p>}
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
    void send("dns", { DNS: splitList(servers), Search: splitList(search) }, "Zapisano ustawienia DNS");
  };
  return (
    <section className="setting">
      <h2 className="p-heading--5">DNS</h2>
      <p>Ustawienia trafiają do sieci net0 i do nowych profili klientów. W już wydanych trzeba zmienić linię DNS ręcznie.</p>
      <form onSubmit={submit}>
        <Input label="Serwery DNS" type="text" value={servers} onChange={(e) => setServers(e.target.value)} help="Adresy IPv4 po przecinku. Puste pole: profil nie zmienia DNS urządzenia." />
        <Input label="Domeny wyszukiwania" type="text" value={search} onChange={(e) => setSearch(e.target.value)} help="Po przecinku. W profilach działają tylko razem z serwerami DNS." />
        <Button type="submit" disabled={busy}>
          Zapisz
        </Button>
      </form>
    </section>
  );
};

export const Settings = () => {
  const { view } = useStore();
  return (
    <Page title="Ustawienia">
      <DnsSettings key={String(view.State.Settings.Updated)} />
      <section className="setting">
        <h2 className="p-heading--5">Wygląd</h2>
        <ThemeSwitcher />
      </section>
    </Page>
  );
};
