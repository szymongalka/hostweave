// SPDX-License-Identifier: AGPL-3.0-or-later

import { Application, AppStatus, Button, SideNavigationItem, SkipLink } from "@canonical/react-components";
import { useState } from "react";
import { Navigate, NavLink, Route, Routes } from "react-router-dom";
import { AccessPage } from "./access";
import { brand, Mark } from "./brand";
import { Firewall } from "./firewall";
import { Icon } from "./Icon";
import { Clients, Dashboard, Hosts, Instances, Settings } from "./pages";
import { stale } from "./model";
import { useStore } from "./store";

const pages = [
  ["pulpit", "Pulpit", "switcher-dashboard"],
  ["instancje", "Instancje", "pods"],
  ["klienci", "Klienci", "user-group"],
  ["dostep", "Dostęp", "private-key"],
  ["hosty", "Hosty", "machines"],
  ["firewall", "Firewall", "security"],
  ["ustawienia", "Ustawienia", "settings"],
];

const Logo = () => {
  return (
    <NavLink className="p-panel__logo" to="/pulpit">
      <Mark />
      <span className="logo-text p-heading--4">{brand.name} UI</span>
    </NavLink>
  );
};

const Navigation = () => {
  const { session, logout } = useStore();
  const [open, setOpen] = useState(false);
  const item = (to: string, label: string, icon: string) => (
    <SideNavigationItem key={to}>
      <NavLink className="p-side-navigation__link" to={`/${to}`} onClick={() => setOpen(false)}>
        <Icon name={icon} className="p-side-navigation__icon is-light" />
        <span className="p-side-navigation__label">{label}</span>
      </NavLink>
    </SideNavigationItem>
  );
  return (
    <>
      <header className="l-navigation-bar">
        <div className="p-panel is-dark">
          <div className="p-panel__header">
            <Logo />
            <div className="p-panel__controls">
              <Button dense className="p-panel__toggle" onClick={() => setOpen(true)}>
                Menu
              </Button>
            </div>
          </div>
        </div>
      </header>
      <nav aria-label="Menu główne" className={`l-navigation ${open ? "is-pinned" : "is-collapsed"}`}>
        <div className="l-navigation__drawer">
          <div className="p-panel is-dark">
            <div className="p-panel__header is-sticky">
              <Logo />
              <div className="p-panel__controls u-hide--medium u-hide--large">
                <Button appearance="base" hasIcon className="is-dark u-no-margin" aria-label="Zamknij menu" onClick={() => setOpen(false)}>
                  <Icon name="close" />
                </Button>
              </div>
            </div>
            <div className="p-panel__content">
              <div className="p-side-navigation--icons is-dark sidenav-scroll">
                <ul className="p-side-navigation__list sidenav-list">{pages.map(([to, label, icon]) => item(to, label, icon))}</ul>
              </div>
              {session.Login === "OIDC" && (
                <div className="p-side-navigation--icons is-dark sidenav-bottom">
                  <ul className="p-side-navigation__list sidenav-list">
                    <SideNavigationItem>
                      <button type="button" className="p-side-navigation__link" onClick={() => void logout()}>
                        <Icon name="log-out" className="p-side-navigation__icon is-light" />
                        <span className="p-side-navigation__label">Wyloguj</span>
                      </button>
                    </SideNavigationItem>
                  </ul>
                </div>
              )}
            </div>
          </div>
        </div>
      </nav>
    </>
  );
};

export const App = () => {
  const { view, session, hosts, policy } = useStore();
  return (
    <Application id="l-application">
      <SkipLink mainId="main-content" />
      <Navigation />
      <Routes>
        <Route path="/pulpit" element={<Dashboard />} />
        <Route path="/instancje" element={<Instances />} />
        <Route path="/klienci" element={<Clients />} />
        <Route path="/dostep" element={<AccessPage />} />
        <Route path="/hosty" element={<Hosts />} />
        <Route path="/firewall" element={<Firewall />} />
        <Route path="/ustawienia" element={<Settings />} />
        <Route path="*" element={<Navigate to="/pulpit" replace />} />
      </Routes>
      <AppStatus className="status-bar">
        <span>Hosty online: {hosts.filter((h) => !stale(view, h.ID)).length}/{hosts.length}</span>
        <span>Zapora włączona: {policy.Locked.length}/{hosts.length}</span>
        <span>Logowanie: {session.Login} ({session.Name})</span>
        <span className="about">{brand.name} {view.Status[view.Self]?.Version}, licencja AGPL-3.0</span>
      </AppStatus>
    </Application>
  );
};
