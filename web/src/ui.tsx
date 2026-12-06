// SPDX-License-Identifier: AGPL-3.0-or-later

import { AppMain, Button, Input, Modal, Notification, SearchBox, SidePanel } from "@canonical/react-components";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Icon } from "./Icon";
import { useStore } from "./store";

export const State = ({ kind, children }: { kind: "ok" | "warn" | "bad" | "off"; children: ReactNode }) => (
  <span className="state">
    <i className={`dot ${kind}`} aria-hidden="true" />
    {children}
  </span>
);

const TrialBar = ({ until }: { until: number }) => {
  const { settle } = useStore();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [until]);
  const left = Math.max(0, Math.ceil((until - now) / 1000));
  return (
    <Notification
      severity="caution"
      className="trial"
      title={<>Zmiany działają na próbę, cofną się za <span role="timer">{`${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`}</span></>}
      actions={[
        <Button key="confirm" dense appearance="positive" onClick={() => settle(true)}>Zatwierdź</Button>,
        <Button key="revert" dense onClick={() => settle(false)}>Cofnij</Button>,
      ]}
    >
      Sprawdź dostęp w nowym połączeniu. Bez zatwierdzenia cały zestaw zmian wróci do ostatniej zatwierdzonej wersji.
    </Notification>
  );
};

export const Page = ({ title, search, action, children }: { title: string; search?: (v: string) => void; action?: ReactNode; children: ReactNode }) => {
  const { trialUntil } = useStore();
  return (
    <AppMain id="main-content">
      <div className="p-panel">
        {trialUntil && <TrialBar until={trialUntil} />}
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

export const Aside = ({ title, close, children }: { title: string; close: () => void; children: ReactNode }) => (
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
export const Danger = ({ title, text, action, close, run }: { title: string; text: string; action: string; close: () => void; run: () => void }) => {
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

export const head = (...names: string[]) => names.map((content) => ({ content, sortKey: content }));
export const row = (key: string, selected: boolean, select: () => void, cells: Record<string, [ReactNode, string | number]>) => ({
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
