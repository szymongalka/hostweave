// SPDX-License-Identifier: AGPL-3.0-or-later

// Sample agent for `npm run dev`. It is not part of the built panel.
import type { Plugin } from "vite";
import { createHash } from "node:crypto";
import type { Access, Cert, Client, ClientReq, Instance, Policy, PolicyReq, Rule, Settings, Status } from "./src/api";

const stamp = () => `${Date.now()}000000`;
const seconds = () => Math.floor(Date.now() / 1000);
const key = (name: string) => btoa(name.padEnd(32, "."));

const host = (ID: number, Name: string, Endpoint = "") => ({ ID, Name, PubKey: key(Name), Endpoint, Updated: stamp(), Deleted: false, Pending: false, Inviter: 0, Expires: 0 });
const client = (User: string, Name: string, IP: string, Keepalive: number): Client => ({ IP, Name, User, PubKey: key(Name), Keepalive, Disabled: false, Deleted: false });
const instance = (Name: string, IP: string, Type = "container", Status = "Running", Project = "default"): Instance => ({
  Name,
  Project,
  Type,
  Status,
  Nics: [{ Device: "eth0", Network: IP.startsWith("172") ? "pub0" : "net0", IP, Current: Status === "Running" ? IP : "" }],
});
const status = (Paths: Status["Paths"], Instances: Instance[], Errors: string[] | null = null): Status => ({ Paths, Instances, Jobs: null, Clients: {}, Policy: 0, Errors, Version: "26.12.0 (0a1b2c3)" });

const cert = (Name: string, Fingerprint: string, years = 2, Deleted = false): Cert => ({ Fingerprint, Name, Expires: seconds() + years * 31_536_000, Deleted });

const state = {
  Certs: Object.fromEntries([cert("jan-laptop", "a".repeat(64)), cert("anna-office", "b".repeat(64), 1), cert("old-tablet", "c".repeat(64), 1, true)].map((c) => [c.Fingerprint, c])),
  Hosts: Object.fromEntries([host(1, "waw-1", "198.51.100.11:51820"), host(2, "fra-1", "203.0.113.20:51820"), host(3, "home"), host(4, "office")].map((h) => [h.ID, h])),
  Clients: Object.fromEntries([client("jan", "laptop", "100.96.10.10", 5), client("jan", "phone", "100.96.10.11", 25), client("anna", "accounting", "100.112.10.10", 25), client("piotr", "tablet", "100.112.10.11", 25)].map((c) => [c.IP, c])),
  Access: {
    Cur: {
      Locked: [1, 2],
      Rules: [
        { ID: "1", Host: 0, Proto: "tcp", Ports: "22", From: "203.0.113.0/24", Note: "SSH from the office" },
        { ID: "2", Host: 1, Proto: "tcp", Ports: "443", From: "internet", Note: "Website" },
      ],
      Groups: { accounting: ["172.16.1.3:443/tcp"], developers: ["100.72.1.9:22/tcp", "isolated"] },
      Users: { anna: ["accounting"], jan: ["admin"] },
    },
    Prev: null,
    Until: 0,
    Updated: stamp(),
  } as Access,
  Settings: { DNS: null, Search: null, Updated: 0 } as Settings,
};
const statuses: Record<number, Status> = {
  1: status({ 2: 2, 3: 3 }, [instance("database", "100.72.1.4"), instance("monitoring", "100.72.1.21")]),
  2: status({ 1: 1, 3: 1 }, [instance("git", "100.72.1.9"), instance("website", "172.16.1.3", "container", "Running", "services")]),
  3: status({ 1: 1, 2: 1 }, [instance("backups", "100.72.1.17", "virtual-machine")], ["ACL: www differs here from the one in the network; rename it or make the content the same"]),
  4: status(null, [instance("tests", "100.72.1.30", "virtual-machine", "Stopped")]),
};
statuses[1].Clients = { "100.96.10.10": { Claim: 2, Handshake: seconds() } };
statuses[2].Clients = { "100.96.10.11": { Claim: 1, Handshake: seconds() - 7000 } };

for (const s of Object.values(statuses)) s.Certs = ["a".repeat(64)];
statuses[1].Certs!.push("b".repeat(64));
statuses[4].Certs!.push("c".repeat(64));

const edit: Record<string, (p: { [K in keyof Policy]: NonNullable<Policy[K]> }, q: PolicyReq) => void> = {
  lock: (p, q) => p.Locked.push(q.Host!),
  unlock: (p, q) => (p.Locked = p.Locked.filter((h) => h !== q.Host)),
  open: (p, q) => p.Rules.push({ ...(q.Rule as Rule), ID: stamp().slice(6, 13) }),
  close: (p, q) => (p.Rules = p.Rules.filter((r) => r.ID !== q.Rule!.ID)),
  group: (p, q) => (p.Groups[q.Name!] = q.List!),
  "group-remove": (p, q) => delete p.Groups[q.Name!],
  user: (p, q) => (q.List!.length ? (p.Users[q.Name!] = q.List!) : delete p.Users[q.Name!]),
};

function settle() {
  const { Prev, Until, Updated } = state.Access;
  if (Prev && Date.now() >= Number(Until) / 1e6) state.Access = { Cur: Prev, Prev: null, Until: 0, Updated: String(BigInt(Updated) + 1n) };
}

const routes: Record<string, (q: any) => unknown> = {
  "GET /view": () => {
    settle();
    for (const s of Object.values(statuses)) s.Policy = state.Access.Updated;
    return { Self: 1, State: state, Status: statuses, Age: { 1: 1, 2: 3, 3: 2, 4: 95 } };
  },
  "POST /policy": (q: PolicyReq) => {
    settle();
    const { Cur, Prev } = state.Access;
    if (q.Action === "confirm" || q.Action === "revert") {
      if (!Prev) throw new Error("no change is waiting for confirmation");
      state.Access = { Cur: q.Action === "confirm" ? Cur : Prev, Prev: null, Until: 0, Updated: stamp() };
      return { ID: "", Until: 0 };
    }
    const next = structuredClone(Cur) as Parameters<(typeof edit)[string]>[0];
    edit[q.Action](next, q);
    state.Access = { Cur: next, Prev: Prev ?? Cur, Until: `${Date.now() + 120_000}000000`, Updated: stamp() };
    return { ID: "", Until: state.Access.Until };
  },
  "POST /client": (q: ClientReq) => {
    if (q.Action === "add") {
      if (Object.values(state.Clients).some((c) => !c.Deleted && c.User === q.User && c.Name === q.Name)) throw new Error(`client ${q.User}/${q.Name} already exists`);
      const ip = `100.${q.External ? 112 : 96}.20.${Object.keys(state.Clients).length + 1}`;
      return (state.Clients[ip] = { ...client(q.User!, q.Name!, ip, q.Keepalive!), PubKey: q.PubKey! });
    }
    const c = state.Clients[q.IP!];
    if (q.Action === "rekey") c.PubKey = q.PubKey!;
    else if (q.Action === "remove") c.Deleted = true;
    else c.Disabled = q.Action === "disable";
    return c;
  },
  "POST /cert": (q: { Action: string; Name: string; Data: string; Fingerprint: string }) => {
    if (q.Action === "add") {
      if (Object.values(state.Certs).some((c) => !c.Deleted && c.Name === q.Name)) throw new Error(`certificate ${q.Name} already exists`);
      const id = createHash("sha256").update(Buffer.from(q.Data, "base64")).digest("hex");
      for (const n of [1, 2, 3]) setTimeout(() => statuses[n].Certs!.push(id), 2000 * n);
      return (state.Certs[id] = cert(q.Name, id));
    }
    state.Certs[q.Fingerprint].Deleted = true;
    for (const n of [1, 2, 3]) setTimeout(() => (statuses[n].Certs = statuses[n].Certs!.filter((f) => f !== q.Fingerprint)), 2000 * n);
    return state.Certs[q.Fingerprint];
  },
  "POST /move": (q: { Name: string; Project: string; From: number; To: number }) => {
    const text = `${q.Name} → ${state.Hosts[q.To].Name}`;
    const job = { ID: `${q.Project}/${q.Name}@${stamp()}`, Text: `${text}: copying data`, Done: false, Error: false, Started: seconds() };
    const from = statuses[q.From];
    from.Jobs = [...(from.Jobs ?? []), job];
    setTimeout(() => {
      const moved = from.Instances!.find((i) => i.Name === q.Name && i.Project === q.Project)!;
      from.Instances = from.Instances!.filter((i) => i !== moved);
      statuses[q.To].Instances!.push(moved);
      Object.assign(job, { Done: true, Text: `${text}: done in 5 s` });
    }, 5000);
    return { ...job };
  },
  "POST /dns": (s: Settings) => {
    const bad = s.DNS?.find((d) => !/^[\d.]+$/.test(d));
    if (bad) throw new Error(`"${bad}" is not an IPv4 address`);
    state.Settings = { ...s, Updated: stamp() };
    return true;
  },
  "POST /remove": (id: number) => {
    state.Hosts[id].Deleted = true;
    delete statuses[id];
    return true;
  },
  "POST /invite": () => ({ Command: `curl -fsSL https://example.com/26.12.0/install.sh | sudo sh -s -- join hostweave1.${"example".repeat(32)}` }),
};

export const sampleAgent = (): Plugin => ({
  name: "sample-agent",
  apply: "serve",
  configureServer: ({ middlewares }) => {
    let login = true;
    middlewares.use(async (req, res, next) => {
      const path = req.url!.split("?")[0];
      const reply = (code: number, body: string) => {
        res.statusCode = code;
        res.end(body);
      };
      if (path === "/auth/oidc") {
        login = true;
        res.setHeader("Location", "/");
        return reply(302, "");
      }
      if (path === "/auth/logout") {
        login = false;
        return reply(200, "true");
      }
      if (!path.startsWith("/api/")) return next();
      if (!login) return reply(401, JSON.stringify({ OIDC: true }));
      if (path === "/api/session") return reply(200, JSON.stringify({ Login: "OIDC", Name: "jan@example.com", OIDC: true }));
      const route = routes[`${req.method} ${path.slice(4)}`];
      if (!route || (req.method === "POST" && req.headers["x-hostweave"] !== "1")) return reply(404, "no such resource");
      let body = "";
      for await (const part of req) body += part;
      try {
        reply(200, JSON.stringify(route(body && JSON.parse(body))).replace(/"(\d{16,})"/g, "$1"));
      } catch (e) {
        reply(400, (e as Error).message);
      }
    });
  },
});
