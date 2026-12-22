# Dostęp i zapora

## Klienci WireGuard

    hostweave client add laptop --user anna
    hostweave client add telefon --user anna --phone --qr

Profile trafiają do katalogu `użytkownik/urządzenie`, po jednym pliku na host. Z `--qr` program zamiast plików
pokazuje kody do zeskanowania.
Klient ma jeden stały adres i osobny profil dla każdego hosta publicznego (UDP 51821).
Włączaj jeden profil naraz; trasa przechodzi na host, z którym klient połączył się ostatnio.
Klucz prywatny jest tylko w profilu. Po jego utracie wykonaj `hostweave client rekey anna/laptop`.

Adres wewnętrzny (100.96.0.0/12) albo zewnętrzny (`--external`, 100.112.0.0/12) porządkuje urządzenia.
O tym, dokąd klient ma dostęp, decydują wyłącznie grupy.

Profile powstają dla hostów publicznych, które są w sieci w chwili wydania klucza. Po dodaniu takiego hosta wydaj je
ponownie przez `rekey`. Po zmianie adresu hosta popraw w istniejących profilach wiersz `Endpoint`.

`hostweave dns SERWERY --search DOMENY` ustawia DNS w nowych profilach i w sieci `net0`.
Te serwery są na porcie 53 dostępne dla każdego klienta, także bez grupy.

## Grupy dostępu

    hostweave group set www 100.80.0.5:443 hosts:22
    hostweave user set anna www
    hostweave user set jan admin
    hostweave confirm

Grupa to lista miejsc, opcjonalnie z portem: `all`, `hosts`, `instances`, `isolated`, `clients`, adres albo sieć.
Użytkownik dostaje grupy, a obejmują one wszystkie jego urządzenia. Bez grupy nie ma dostępu do niczego poza serwerem DNS.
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
- Host za NAT z włączoną zaporą nadal przyjmuje SSH z prywatnych sieci IPv4.
- Zamykane są karty, przez które prowadzi trasa domyślna IPv4 lub IPv6, razem z portami przekazanymi do kontenerów.
  Inne karty zostają otwarte. Przy starcie systemu zapora włącza się po uruchomieniu sieci.
- Inne zapory na hoście działają niezależnie.

## Cofanie zmian

Zmiana zapory, portów, grup lub użytkowników działa próbnie przez 2 minuty. Bez `hostweave confirm` każdy host
sam wraca do ostatniej zatwierdzonej konfiguracji, także odcięty od reszty sieci. Kolejne zmiany w czasie próby
cofają się razem. Zatwierdzić można dopiero wtedy, gdy wszystkie dostępne hosty wdrożyły zmianę.
Hosty muszą mieć zsynchronizowany zegar (NTP): przy różnicy ponad 2 minut zmiana może cofnąć się od razu.

Wyłączenie i usunięcie klienta oraz zmiana adresu hosta działają od razu i same się nie cofają.
Gdy dwie rozłączone części sieci zmienią dostęp niezależnie, po połączeniu obowiązuje nowsza konfiguracja.

## Ruch między instancjami

Steruj nim przez ACL w webui Incusa. ACL z projektu `default` utworzone, zmienione lub usunięte na jednym hoście
agent powiela na pozostałych, więc instancja ma swoje reguły także po przeniesieniu.

- W regułach podawaj adresy. Nazw innych ACL Incus na sieciach typu bridge nie obsługuje.
- Projekty z `features.networks=false` korzystają ze wspólnych sieci i ACL. Własnych sieci projektu Hostweave nie łączy.
- ACL używanego przez instancję Incus nie pozwoli usunąć. Host pokaże wtedy błąd i spróbuje ponownie.
- Jeśli dołączający host ma już ACL o tej samej nazwie i innej treści, agent go nie zmienia i zgłasza konflikt.
