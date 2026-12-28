// SPDX-License-Identifier: AGPL-3.0-or-later

import { AppMain, Button, Modal, Notification, SearchBox, SidePanel } from "@canonical/react-components";
import { type ReactNode, useEffect, useState } from "react";
import { brand } from "./brand";
import { language, t } from "./i18n";
import { Icon } from "./Icon";
import { useStore } from "./store";

export const State = ({ kind, children }: { kind: "ok" | "warn" | "bad" | "off"; children: ReactNode }) => (
  <span className="state">
    <i className={`dot ${kind}`} aria-hidden="true" />
    {children}
  </span>
);

const LinkBar = () => {
  const { loaded, offline } = useStore();
  if (!offline) return null;
  return (
    <Notification severity="negative" title={t("No connection to the agent")}>
      {t("The data shown is from %s.", new Date(loaded).toLocaleTimeString(language))}
    </Notification>
  );
};

const TrialBar = ({ until }: { until: number }) => {
  const { change, busy, skew } = useStore();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [until]);
  const left = Math.max(0, Math.ceil((until - now - skew) / 1000));
  return (
    <Notification
      severity="caution"
      title={<>{t("The changes are on trial and will be reverted in")} <span role="timer">{`${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`}</span></>}
      actions={[
        <Button key="confirm" dense appearance="positive" disabled={busy} onClick={() => void change({ Action: "confirm" }, t("Access changes confirmed"))}>{t("Confirm")}</Button>,
        <Button key="revert" dense disabled={busy} onClick={() => void change({ Action: "revert" }, t("Access changes reverted"))}>{t("Revert")}</Button>,
      ]}
    >
      {t("Check access over a new connection. Without confirmation all the changes return to the last confirmed version.")}
    </Notification>
  );
};

export const Page = ({ title, search, action, children }: { title: string; search?: (v: string) => void; action?: ReactNode; children: ReactNode }) => {
  const { trialUntil } = useStore();
  useEffect(() => {
    document.title = `${title} - ${brand.name} UI`;
    return () => void (document.title = `${brand.name} UI`); // the login page
  }, [title]);
  return (
    <AppMain id="main-content" tabIndex={-1}>
      <div className="p-panel">
        <div className="notices">
          <LinkBar />
          {trialUntil && <TrialBar until={trialUntil} />}
        </div>
        <div className="p-panel__header page-header">
          <div className="left">
            <h1 className="p-heading--4 u-no-margin--bottom">{title}</h1>
            {search && (
              <div className="search">
                <SearchBox placeholder={t("Search")} onChange={search} />
              </div>
            )}
          </div>
          {action}
        </div>
        <div className="p-panel__content page-body">{children}</div>
      </div>
    </AppMain>
  );
};

export const Details = ({ rows }: { rows: [string, ReactNode][] }) => (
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

// Without this the keyboard would start again from the top of the page after a panel or a dialog closes.
const giveBack = (opener: Element | null) => {
  const lost = !document.activeElement || document.activeElement === document.body;
  if (lost && opener instanceof HTMLElement && opener.isConnected) opener.focus();
};

export const Aside = ({ title, close, children }: { title: string; close: () => void; children: ReactNode }) => {
  const [heading, setHeading] = useState<HTMLElement | null>(null);
  useEffect(() => {
    if (!heading) return;
    const opener = document.activeElement;
    heading.focus();
    return () => giveBack(opener);
  }, [heading, title]);
  return (
    <SidePanel pinned width="narrow">
      <SidePanel.Sticky>
        <SidePanel.Header>
          <SidePanel.HeaderTitle>
            <span ref={setHeading} tabIndex={-1}>
              {title}
            </span>
          </SidePanel.HeaderTitle>
          <SidePanel.HeaderControls>
            <Button appearance="base" className="u-no-margin--bottom" hasIcon aria-label={t("Close")} onClick={close}>
              <Icon name="close" />
            </Button>
          </SidePanel.HeaderControls>
        </SidePanel.Header>
      </SidePanel.Sticky>
      <SidePanel.Content>{children}</SidePanel.Content>
    </SidePanel>
  );
};

export const Danger = ({ title, action, close, run, children }: { title: string; action: string; close: () => void; run: () => void; children: ReactNode }) => {
  const [opener] = useState(() => document.activeElement); // read here, because the dialog takes the focus before any effect runs
  useEffect(() => () => giveBack(opener), [opener]);
  return (
    <Modal
      close={close}
      title={title}
      buttonRow={
        <>
          <Button onClick={close}>{t("Cancel")}</Button>
          <Button
            appearance="negative"
            onClick={() => {
              close();
              run();
            }}
          >
            {action}
          </Button>
        </>
      }
    >
      {children}
    </Modal>
  );
};

const columns = {
  Access: t("Access"),
  "Access from": t("Access from"),
  Action: t("Action"),
  Address: t("Address"),
  Description: t("Description"),
  Devices: t("Devices"),
  Firewall: t("Firewall"),
  Group: t("Group"),
  Groups: t("Groups"),
  Host: t("Host"),
  Instances: t("Instances"),
  Kind: t("Kind"),
  "Last seen": t("Last seen"),
  Name: t("Name"),
  Network: t("Network"),
  Port: t("Port"),
  State: t("State"),
  Targets: t("Targets"),
  Type: t("Type"),
  User: t("User"),
  Users: t("Users"),
  "Valid until": t("Valid until"),
  Version: t("Version"),
  "Via host": t("Via host"),
  "Waiting for": t("Waiting for"),
};
type Column = keyof typeof columns;

export const head = (...names: Column[]) => names.map((name) => ({ content: columns[name], sortKey: name }));
export const row = (key: string, selected: boolean, select: () => void, cells: Partial<Record<Column, [ReactNode, string | number]>>) => ({
  key,
  className: `clickable ${selected ? "is-selected" : ""}`,
  onClick: select,
  columns: Object.entries(cells).map(([name, [content]], i) => ({
    content: i ? content : <Button appearance="link" className="u-no-margin--bottom u-no-padding--top">{content}</Button>,
    "aria-label": columns[name as Column],
    role: i ? "cell" : "rowheader",
  })),
  sortData: Object.fromEntries(Object.entries(cells).map(([name, [, sort]]) => [name, sort])),
});
