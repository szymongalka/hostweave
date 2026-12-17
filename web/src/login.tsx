// SPDX-License-Identifier: AGPL-3.0-or-later

import { Button, Notification, Spinner } from "@canonical/react-components";
import type { ReactNode } from "react";
import { brand, Mark } from "./brand";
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
      <Notification severity="negative" title="Brak połączenia z agentem">
        Kolejna próba nastąpi za kilka sekund.
      </Notification>
    ) : (
      <Spinner text="Wczytywanie…" />
    )}
  </Box>
);

export const Login = ({ oidc, expired }: { oidc: boolean; expired: boolean }) => (
  <Box>
    <h1 className="p-heading--4">Logowanie do {brand.name} UI</h1>
    {expired && <Notification severity="caution">Sesja wygasła. Zaloguj się ponownie.</Notification>}
    {oidc && (
      <Button element="a" href="/auth/oidc" appearance="positive" hasIcon>
        <Icon name="security" />
        <span>Zaloguj przez OIDC</span>
      </Button>
    )}
    <Button hasIcon onClick={() => location.reload()}>
      <Icon name="certificate" />
      <span>Zaloguj certyfikatem</span>
    </Button>
    <p className="u-text--muted p-text--small">
      Zainstaluj certyfikat klienta w przeglądarce, a jego odcisk dodaj na hoście poleceniem <code>{brand.command} web cert PLIK.crt</code>. Potem uruchom przeglądarkę ponownie.
    </p>
  </Box>
);
