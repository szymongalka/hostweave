// SPDX-License-Identifier: AGPL-3.0-or-later

import { Application, AppStatus, Button, SideNavigationItem } from "@canonical/react-components";
import { useState } from "react";
import { Navigate, NavLink, Route, Routes } from "react-router-dom";
import { AccessPage } from "./access";
import { brand, Mark } from "./brand";
import { Certs } from "./certs";
import { Firewall } from "./firewall";
import { message, otherLanguage, otherLanguageName, setLanguage, t } from "./i18n";
import { Icon } from "./Icon";
import { Clients, Dashboard, Hosts, Instances, Settings } from "./pages";
import { stale } from "./model";
import { useStore } from "./store";

const pages = [
  ["dashboard", t("Dashboard"), "switcher-dashboard"],
  ["instances", t("Instances"), "pods"],
  ["clients", t("Clients"), "user-group"],
  ["access", t("Access"), "private-key"],
  ["certificates", t("Certificates"), "certificate"],
  ["hosts", t("Hosts"), "machines"],
  ["firewall", t("Firewall"), "security"],
  ["settings", t("Settings"), "settings"],
];

// The part of the address after # belongs to the router, so a plain link to #main-content would open another page.
const SkipLink = () => (
  <a
    className="p-link--skip"
    href="#main-content"
    onClick={(e) => {
      e.preventDefault();
      document.getElementById("main-content")?.focus();
    }}
  >
    {t("Skip to main content")}
  </a>
);

const Logo = () => {
  return (
    <NavLink className="p-panel__logo" to="/dashboard">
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
                {t("Menu")}
              </Button>
            </div>
          </div>
        </div>
      </header>
      <nav aria-label={t("Main navigation")} className={`l-navigation ${open ? "is-pinned" : "is-collapsed"}`}>
        <div className="l-navigation__drawer">
          <div className="p-panel is-dark">
            <div className="p-panel__header is-sticky">
              <Logo />
              <div className="p-panel__controls u-hide--medium u-hide--large">
                <Button appearance="base" hasIcon className="is-dark u-no-margin" aria-label={t("Close menu")} onClick={() => setOpen(false)}>
                  <Icon name="close" />
                </Button>
              </div>
            </div>
            <div className="p-panel__content">
              <div className="p-side-navigation--icons is-dark sidenav-scroll">
                <ul className="p-side-navigation__list sidenav-list">
                  {pages.map(([to, label, icon]) => item(to, label, icon))}
                  <SideNavigationItem>
                    <a className="p-side-navigation__link" href="/ui/">
                      <Icon name="cluster-host" className="p-side-navigation__icon is-light" />
                      <span className="p-side-navigation__label">{t("Remote Incus")}</span>
                    </a>
                  </SideNavigationItem>
                </ul>
              </div>
              <div className="p-side-navigation--icons is-dark sidenav-bottom">
                <ul className="p-side-navigation__list sidenav-list">
                  <SideNavigationItem>
                    <button type="button" className="p-side-navigation__link" lang={otherLanguage} onClick={() => setLanguage(otherLanguage)}>
                      <Icon name="website" className="p-side-navigation__icon is-light" />
                      <span className="p-side-navigation__label">{otherLanguageName}</span>
                    </button>
                  </SideNavigationItem>
                  {session.Login === "OIDC" && (
                    <SideNavigationItem>
                      <button type="button" className="p-side-navigation__link" onClick={() => void logout()}>
                        <Icon name="log-out" className="p-side-navigation__icon is-light" />
                        <span className="p-side-navigation__label">{t("Log out")}</span>
                      </button>
                    </SideNavigationItem>
                  )}
                </ul>
              </div>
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
      <SkipLink />
      <Navigation />
      <Routes>
        <Route path="/dashboard" element={<Dashboard />} />
        <Route path="/instances" element={<Instances />} />
        <Route path="/clients" element={<Clients />} />
        <Route path="/access" element={<AccessPage />} />
        <Route path="/certificates" element={<Certs />} />
        <Route path="/hosts" element={<Hosts />} />
        <Route path="/firewall" element={<Firewall />} />
        <Route path="/settings" element={<Settings />} />
        <Route path="*" element={<Navigate to="/dashboard" replace />} />
      </Routes>
      <AppStatus className="status-bar">
        <span>{t("Hosts online: %s/%s", hosts.filter((h) => !stale(view, h.ID)).length, hosts.length)}</span>
        <span>{t("Firewall on: %s/%s", policy.Locked.length, hosts.length)}</span>
        <span>{t("Login: %s (%s)", message(session.Login), session.Name)}</span>
        <span className="about">{brand.name} {view.Status[view.Self]?.Version}, {t("AGPL-3.0 license")}</span>
      </AppStatus>
    </Application>
  );
};
