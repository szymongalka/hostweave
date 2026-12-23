# Architektura

## Zasady działania

- Nowe instancje tworzysz w webui w sieci `net0` (wspólna) albo `pub0` (izolowana, 172.16.0.0/16).
  Agent w kilka sekund przypina im adres unikalny w całej sieci. Adres możesz też wpisać sam:
  w `net0` od 100.72.1.0 do 100.95.255.254, w `pub0` od 172.16.1.0 do 172.16.255.254. Inny agent zastąpi.
- Jeśli wpisany adres jest zajęty, nowsza instancja dostaje inny. Działająca zacznie go używać po restarcie.
- Webui działa pod `https://100.64.0.N:8443`, o ile Incus nie miał wcześniej innego adresu.
- Agent nie pośredniczy w ruchu. Gdy nie działa, sieć działa dalej.
- Wszystkie hosty muszą być zaufane: każdy może ogłosić dowolny adres, a po pierwszym
  przenoszeniu host źródłowy ma pełny dostęp do Incusa na docelowym.

## Sieć

Hosty łączy pełna siatka WireGuarda. Wewnątrz niej każda para ma tunel GRE, a nim BIRD wymienia trasy przez eBGP z BFD.
Incus ogłasza BIRD-owi adres każdej instancji jako osobną trasę, dlatego adres może przejść na inny host.
Gdy dwa hosty nie łączą się bezpośrednio, ruch idzie przez trzeci.

| Zakres | Przeznaczenie |
|---|---|
| 100.64.0.0/13 | hosty, `100.64.0.N` |
| 100.72.0.0/13, 100.80.0.0/12 | instancje w `net0` |
| 100.96.0.0/12 | klienci wewnętrzni |
| 100.112.0.0/12 | klienci zewnętrzni |
| 172.16.0.0/16 | instancje w izolowanej `pub0` |
| 169.254.0.0/23 | adresy tuneli |

| Port | Dostępny | Do czego |
|---|---|---|
| UDP 51820 | z internetu | połączenia hostów |
| UDP 51821 | z internetu, hosty publiczne | klienci |
| TCP 7946 | tylko w sieci hostów | wymiana stanu agentów |
| TCP 7443 | adres wewnętrzny hosta | panel, domyślnie wyłączony |

MTU siatki to 1304, a tuneli, instancji i klientów 1280.

## Stan

Nie ma serwera głównego. Każdy host trzyma pełną kopię rejestru w `/opt/hostweave/data` i przesyła zmiany pozostałym.
Przy dwóch wersjach wpisu wygrywa nowsza, a usunięcia są zapamiętywane, więc stara kopia ich nie cofnie.
Host uznajemy za niedostępny po 30 s ciszy.

Agent co kilka sekund porównuje rejestr z tym, co działa w systemie, i poprawia różnice. Ruchu nie dotyka:
prowadzą go jądro, WireGuard i trasy z BIRD-a.

## Kod

| Katalog | Zawartość |
|---|---|
| `cmd/hostweave` | polecenia |
| `internal/mesh` | model sieci: hosty, adresy, klienci, dostęp; bez dostępu do systemu |
| `internal/network` | WireGuard, GRE, BIRD, nftables |
| `internal/incus` | API Incusa |
| `internal/agent` | uzgadnianie stanu, przenoszenie, API |
| `internal/api` | połączenia z agentem i typy żądań |
| `internal/panel`, `web` | serwer panelu i interfejs |
| `internal/profile` | profile klientów |
| `internal/setup` | instalacja, aktualizacja, odłączenie |
| `internal/system` | polecenia systemowe i pliki |
| `internal/tui` | interfejs tekstowy |
