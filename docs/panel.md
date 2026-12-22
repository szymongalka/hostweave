# Panel WWW

Panel jest domyślnie wyłączony. Włączasz go osobno na każdym hoście, na którym ma działać:

    hostweave web cert incus-ui.crt
    hostweave web on

Działa pod `https://100.64.0.N:7443`, tylko na adresie wewnętrznym hosta. Klientom VPN dostęp dają grupy,
np. `hosts:7443`; instancje w `net0` widzą stronę logowania. Przeglądarka ostrzeże o certyfikacie samopodpisanym:
porównaj jego odcisk z tym, który pokazuje `hostweave web`.

Zalogowany ma pełną kontrolę nad siecią, więc panel jest dla jednego administratora. Loguje się on na dwa sposoby:

- Certyfikatem klienta w przeglądarce, wpuszczanym po odcisku SHA-256. Może to być ten sam certyfikat co do webui Incusa.
  Działa tylko przy połączeniu wprost z panelem, bez proxy.
- Przez OIDC. U wystawcy wpisz adres powrotu `https://panel.example.com/auth/callback`:

      hostweave web oidc --issuer https://sso.example.com --client-id hostweave --user anna@example.com \
        --url https://panel.example.com --secret-file sekret.txt

  `--user` to `sub` albo e-mail, który wystawca oznacza w tokenie ID jako potwierdzony. `--url` to adres panelu
  w przeglądarce: proxy albo wprost `https://100.64.0.N:7443`. Sekret jest opcjonalny; `--secret-file -` czyta go
  ze standardowego wejścia.

Sesja OIDC trwa 8 godzin. Kończy ją też restart agenta i każda zmiana ustawień panelu.
Certyfikat odbierasz przez `hostweave web cert remove ODCISK`, OIDC przez `hostweave web oidc off`.
