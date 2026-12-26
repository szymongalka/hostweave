// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Notification, Spinner } from "@canonical/react-components";
import type { ReactNode } from "react";
import { brand, Mark } from "./brand";
import { otherLanguage, otherLanguageName, setLanguage, t } from "./i18n";
import { Icon } from "./Icon";

const Box = ({ children }: { children: ReactNode }) => (
  <main className="login">
    <div className="box">
      <Mark />
      {children}
    </div>
  </main>
);

export const Waiting = ({ offline }: { offline: boolean }) => (
  <Box>
    {offline ? (
      <Notification severity="negative" title={t("No connection to the agent")}>
        {t("Next attempt in a few seconds.")}
      </Notification>
    ) : (
      <Spinner text={t("Loading…")} />
    )}
  </Box>
);

export const Login = ({ oidc, expired }: { oidc: boolean; expired: boolean }) => (
  <Box>
    <h1 className="p-heading--4">{t("Log in to %s UI", brand.name)}</h1>
    {expired && <Notification severity="caution">{t("Your session has expired. Log in again.")}</Notification>}
    {oidc && (
      <Button element="a" href="/auth/oidc" appearance="positive" hasIcon>
        <Icon name="security" />
        <span>{t("Log in with OIDC")}</span>
      </Button>
    )}
    <Button hasIcon onClick={() => void fetch("/api/session").finally(() => location.reload())}>
      <Icon name="certificate" />
      <span>{t("Log in with a certificate")}</span>
    </Button>
    <p className="u-text--muted p-text--small">
      {t("Install a client certificate in the browser and add its fingerprint on the host with the command")} <code>{brand.command} web cert {t("FILE.crt")}</code>. {t("Then restart the browser.")}
    </p>
    <Button appearance="base" lang={otherLanguage} onClick={() => setLanguage(otherLanguage)}>
      {otherLanguageName}
    </Button>
  </Box>
);
