# Hostweave

Łączy samodzielne hosty Incus w jedną sieć. Instancje mają adresy ze wspólnej puli i zachowują je po przeniesieniu.

## Wymagania

- Debian 13, uprawnienia roota
- Incus 7.2 lub nowszy (kanał `stable` z https://github.com/zabbly/incus)
- pakiety: `bird2 wireguard-tools nftables`
- brak innych tras w 100.64.0.0/10 i 172.16.0.0/16 oraz brak FRR (sprawdzane przed instalacją)

## Uruchomienie

Skopiuj `dist/hostweave` na każdy host do `/usr/local/bin/hostweave`.

Pierwszy host musi mieć publiczny adres i otwarty port UDP 51820:

    hostweave init --name waw --endpoint 203.0.113.5
    hostweave invite

Na każdym kolejnym (dla publicznego dodaj `--endpoint IP`):

    hostweave join TOKEN --name dom

Samo `hostweave` otwiera TUI. Pozostałe polecenia: `hostweave help`.

## Zasady działania

- Nowe instancje tworzysz w webui w sieci `net0` (wspólna) albo `pub0` (izolowana, 172.16.0.0/16).
  Agent w kilka sekund przypina im adres unikalny w całej sieci. Adres możesz też wpisać sam.
- Jeśli wpisany adres jest zajęty, nowsza instancja dostaje inny. Działająca zacznie go używać po restarcie.
- Webui działa pod `https://100.64.0.N:8443`, o ile Incus nie miał wcześniej innego adresu.
- `hostweave lock` zamyka od strony internetu wszystko poza UDP 51820 i 51821.
  Bez `hostweave lock confirm` cofa się samo po 2 minutach.
- Agent nie pośredniczy w ruchu. Gdy nie działa, sieć działa dalej.
- Wszystkie hosty muszą być zaufane: każdy może ogłosić dowolny adres, a po pierwszym
  przenoszeniu host źródłowy ma pełny dostęp do Incusa na docelowym.

## Pliki

- `/var/lib/hostweave/` - klucz hosta, wspólny sekret i rejestr adresów
- `/etc/bird/bird.conf` - generowany; poprzednia wersja jest w `bird.conf.przed-hostweave`

## Współpraca

Repozytorium jest publiczne. W kodzie, testach i zrzutach ekranu używaj tylko domeny `example.com`
i adresów z zakresów dokumentacyjnych (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24).
Własna domena, hosty, konta i klucze należą do konfiguracji na hoście, nigdy do repozytorium.

## Licencja

GNU AGPL w wersji 3 lub nowszej (`AGPL-3.0-or-later`), zobacz [LICENSE](LICENSE).
Kto udostępnia innym zmienioną wersję, także przez sieć, musi dać im jej kod źródłowy.

Hostweave to niezależny projekt, niezwiązany z twórcami Incusa.
