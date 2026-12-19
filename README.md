# Hostweave

Łączy samodzielne hosty Incus w jedną sieć. Instancje mają adresy ze wspólnej puli i zachowują je po przeniesieniu.

## Wymagania

- Debian 13, uprawnienia roota
- Incus 7.2 lub nowszy (kanał `stable` z https://github.com/zabbly/incus)
- pakiety: `bird2 wireguard-tools nftables`
- brak innych tras w 100.64.0.0/10 i 172.16.0.0/16 oraz brak FRR (sprawdzane przed instalacją)

## Uruchomienie

Skopiuj `dist/hostweave` na każdy host i uruchom stamtąd `init` albo `join`. Program sam zainstaluje się
w `/opt/hostweave`, a potem wystarczy polecenie `hostweave`.

Pierwszy host musi mieć publiczny adres i otwarte porty UDP 51820 (hosty) i 51821 (klienci):

    ./hostweave init --name waw --endpoint 203.0.113.5
    hostweave invite

Na każdym kolejnym (dla publicznego dodaj `--endpoint IP`):

    ./hostweave join TOKEN --name dom

Nieudane `join` powtórz z tym samym tokenem. Host usunięty przez `hostweave remove` wróci do sieci
po `hostweave leave` i nowym zaproszeniu.

Aktualizacja: skopiuj nowy plik na host i wykonaj `./hostweave upgrade`. Hosty aktualizuj po kolei.

Samo `hostweave` otwiera TUI. Pozostałe polecenia: `hostweave help`.

## Zasady działania

- Nowe instancje tworzysz w webui w sieci `net0` (wspólna) albo `pub0` (izolowana, 172.16.0.0/16).
  Agent w kilka sekund przypina im adres unikalny w całej sieci. Adres możesz też wpisać sam.
- Jeśli wpisany adres jest zajęty, nowsza instancja dostaje inny. Działająca zacznie go używać po restarcie.
- Webui działa pod `https://100.64.0.N:8443`, o ile Incus nie miał wcześniej innego adresu.
- Agent nie pośredniczy w ruchu. Gdy nie działa, sieć działa dalej.
- Wszystkie hosty muszą być zaufane: każdy może ogłosić dowolny adres, a po pierwszym
  przenoszeniu host źródłowy ma pełny dostęp do Incusa na docelowym.

## Klienci WireGuard

    hostweave client add laptop --user anna
    hostweave client add telefon --user anna --phone --qr

Profile trafiają do katalogu `użytkownik/urządzenie`, po jednym pliku na host.
Klient ma jeden stały adres i osobny profil dla każdego hosta publicznego (UDP 51821).
Włączaj jeden profil naraz; trasa przechodzi na host, z którym klient połączył się ostatnio.
Klucz prywatny jest tylko w profilu. Po jego utracie wykonaj `hostweave client rekey anna/laptop`.

Adres wewnętrzny (100.96.0.0/12) albo zewnętrzny (`--external`, 100.112.0.0/12) porządkuje urządzenia.
O tym, dokąd klient ma dostęp, decydują wyłącznie grupy.

`hostweave dns SERWERY --search DOMENY` ustawia DNS w nowych profilach i w sieci `net0`.

## Grupy dostępu

    hostweave group set www 100.80.0.5:443 hosts:22
    hostweave user set anna www
    hostweave user set jan admin
    hostweave confirm

Grupa to lista miejsc, opcjonalnie z portem: `all`, `hosts`, `instances`, `isolated`, `clients`, adres albo sieć.
Użytkownik dostaje grupy, a obejmują one wszystkie jego urządzenia. Bez grupy nie ma dostępu do niczego.
Wbudowana grupa `admin` obejmuje całą sieć. Grupy mówią, dokąd urządzenie może się połączyć;
połączeń od instancji do urządzenia nie ograniczają.

## Zapora hostów

    hostweave firewall
    hostweave firewall on waw
    hostweave firewall open 443 --host all
    hostweave firewall close 1
    hostweave confirm

- Włączona zapora zamyka od strony internetu wszystko poza WireGuardem i ICMP. Nowy host ma ją wyłączoną,
  żeby instalacja nie odcięła SSH.
- Reguły tylko otwierają porty, więc ich kolejność nie ma znaczenia. `--from` zawęża je do sieci, np. `203.0.113.0/24`.
- Host za NAT z włączoną zaporą nadal przyjmuje SSH z sieci prywatnej.
- Zamykane są karty, przez które prowadzi trasa domyślna IPv4 lub IPv6, razem z portami przekazanymi do kontenerów.
  Inne karty zostają otwarte. Przy starcie systemu zapora włącza się po uruchomieniu sieci.
- Inne zapory na hoście działają niezależnie.

## Ruch między instancjami

Steruj nim przez ACL w webui Incusa. ACL z projektu `default` utworzone, zmienione lub usunięte na jednym hoście
agent powiela na pozostałych, więc instancja ma swoje reguły także po przeniesieniu.

- W regułach podawaj adresy. Nazw innych ACL Incus na sieciach typu bridge nie obsługuje.
- Projekty z `features.networks=false` korzystają ze wspólnych sieci i ACL. Własnych sieci projektu Hostweave nie łączy.
- ACL używanego przez instancję Incus nie pozwoli usunąć. Host pokaże wtedy błąd i spróbuje ponownie.
- Jeśli dołączający host ma już ACL o tej samej nazwie i innej treści, agent go nie zmienia i zgłasza konflikt.

## Panel WWW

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

## Cofanie zmian

Zmiana zapory, portów, grup lub użytkowników działa próbnie przez 2 minuty. Bez `hostweave confirm` każdy host
sam wraca do ostatniej zatwierdzonej konfiguracji, także odcięty od reszty sieci. Kolejne zmiany w czasie próby
cofają się razem. Zatwierdzić można dopiero wtedy, gdy wszystkie dostępne hosty wdrożyły zmianę.
Hosty muszą mieć zsynchronizowany zegar (NTP): host spieszący się o ponad 2 minuty od razu cofa każdą zmianę.

Wyłączenie i usunięcie klienta oraz zmiana adresu hosta działają od razu i same się nie cofają.
Gdy dwie rozłączone części sieci zmienią dostęp niezależnie, po połączeniu obowiązuje nowsza konfiguracja.

## Budowanie

    (cd web && npm ci && npm run build)
    CGO_ENABLED=0 GOOS=linux go build -trimpath -o dist/hostweave .
    go test -race .

Pierwszy krok buduje panel do `web/dist`, skąd trafia on do binarki. Można go pominąć: agent i testy działają
bez niego, a panel ma wtedy samo API.

`cd web && npm run dev` uruchamia interfejs na przykładowych danych, bez agenta.

## Pliki

Wszystko jest w `/opt/hostweave`, a w systemie są tylko linki. Katalog musi leżeć na głównym systemie plików,
bo usługi startują przed dodatkowymi dyskami.

- `bin/hostweave` - program; link `/usr/local/bin/hostweave`
- `data/` - klucz hosta, wspólny sekret, rejestr adresów i ustawienia panelu, dostępne tylko dla roota
- `etc/bird.conf` - generowany; link `/etc/bird/bird.conf`, obok poprzednia wersja `bird.conf.przed-hostweave`
- `etc/sysctl.conf` - link `/etc/sysctl.d/99-hostweave.conf`; dzięki niemu Incus startuje także bez sieci Hostweave
- `systemd/` - usługi `hostweave` i `hostweave-net`; linki w `/etc/systemd/system/`

## Współpraca

Repozytorium jest publiczne. W kodzie, testach i zrzutach ekranu używaj tylko domeny `example.com`
i adresów z zakresów dokumentacyjnych (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24).
Własna domena, hosty, konta i klucze należą do konfiguracji na hoście, nigdy do repozytorium.

## Licencja

GNU AGPL w wersji 3 lub nowszej (`AGPL-3.0-or-later`), zobacz [LICENSE](LICENSE).
Kto udostępnia innym zmienioną wersję, także przez sieć, musi dać im jej kod źródłowy.

Hostweave to niezależny projekt, niezwiązany z twórcami Incusa.
