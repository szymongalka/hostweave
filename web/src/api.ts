// SPDX-License-Identifier: AGPL-3.0-or-later

import { t } from "./i18n";

// Field names match the structs of the agent; Go writes empty lists as null.
export type List = string[] | null;
export type Stamp = number | string; // nanoseconds; a string when the number does not fit in Number

export type Host = { ID: number; Name: string; PubKey: string; Endpoint: string; Deleted: boolean; Pending: boolean };
export type Client = { IP: string; Name: string; User: string; PubKey: string; Keepalive: number; Disabled: boolean; Deleted: boolean };
export type Cert = { Fingerprint: string; Name: string; Expires: number; Deleted: boolean };
export type Settings = { DNS: List; Search: List; Updated: Stamp };
export type Rule = { ID: string; Host: number; Proto: string; Ports: string; From: string; Note: string };
export type Policy = { Locked: number[] | null; Rules: Rule[] | null; Groups: Record<string, string[]> | null; Users: Record<string, string[]> | null };
export type Access = { Cur: Policy; Prev: Policy | null; Until: Stamp; Updated: Stamp };
export type Nic = { Device: string; Network: string; IP: string; Current: string };
export type Instance = { Name: string; Project: string; Type: string; Status: string; Nics: Nic[] | null };
export type Job = { ID: string; Text: string; Done: boolean; Error: boolean; Started: number };
export type ClientStat = { Claim: number; Handshake: number };
export type Status = { Paths: Record<number, number> | null; Instances: Instance[] | null; Jobs: Job[] | null; Clients: Record<string, ClientStat> | null; Certs?: List; Policy: Stamp; Errors: List; Version: string };
export type View = {
  Self: number;
  State: { Hosts: Record<number, Host>; Clients: Record<string, Client>; Certs?: Record<string, Cert> | null; Access: Access; Settings: Settings };
  Status: Record<number, Status>;
  Age: Record<number, number>;
};
export type Session = { Login: string; Name: string; OIDC: boolean };

export type PolicyReq = { Action: string; Host?: number; Rule?: Partial<Rule>; Name?: string; List?: string[] };
export type ClientReq = { Action: string; IP?: string; Name?: string; User?: string; PubKey?: string; External?: boolean; Keepalive?: number };

export class Unauthorized extends Error {
  constructor(readonly oidc?: boolean) {
    super(t("The session has expired."));
  }
}

export async function request(path: string, init?: RequestInit) {
  const res = await fetch(path, init).catch(() => {
    throw new Error(t("No response from the agent. Check whether the change was saved."));
  });
  if (res.status === 401) throw new Unauthorized((await res.json().catch(() => null))?.OIDC);
  if (!res.ok) {
    const page = res.headers.get("Content-Type")?.startsWith("text/html"); // from a proxy in front of the panel; the agent sends plain text
    throw new Error((!page && (await res.text()).trim()) || t("Server error (%d)", res.status));
  }
  return res;
}

export const post = (path: string, body: unknown = null) =>
  request(path, { method: "POST", signal: AbortSignal.timeout(30_000), headers: { "Content-Type": "application/json", "X-Hostweave": "1" }, body: JSON.stringify(body) });

const exact = (_: string, value: unknown, context?: { source: string }) => (typeof value === "number" && !Number.isSafeInteger(value) ? (context?.source ?? value) : value);

export const parse = async <T,>(res: Response): Promise<T> => JSON.parse(await res.text(), exact as (key: string, value: unknown) => unknown);
