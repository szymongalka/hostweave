# Instalacja

## Wymagania

- Debian 13, uprawnienia roota
- Incus 7.2 lub nowszy (kanał `stable` z https://github.com/zabbly/incus)
- pakiety: `bird2 wireguard-tools nftables`
- wolne porty TCP 179 i 7946 oraz UDP 51820 i 51821
- brak innych tras w 100.64.0.0/10 i 172.16.0.0/16 oraz brak FRR

Program sprawdza to przed instalacją i niczego nie zmienia, jeśli coś koliduje.

## Pierwszy host

Musi mieć publiczny adres i otwarte porty UDP 51820 (hosty) i 51821 (klienci). Skopiuj program na host i uruchom:

    ./hostweave init --name waw --endpoint 203.0.113.5

Program sam zainstaluje się w `/opt/hostweave`, a potem wystarczy polecenie `hostweave`.

## Kolejne hosty

Na dowolnym hoście sieci utwórz jednorazowy token, ważny godzinę:

    hostweave invite

Na nowym hoście (dla publicznego dodaj `--endpoint IP`):

    ./hostweave join TOKEN --name dom

Nieudane albo przerwane `join` powtórz z tym samym tokenem. Jeśli host należy już do sieci, a przerwała się sama
instalacja, dokończy ją `./hostweave upgrade`.

## Aktualizacja

Skopiuj nowy plik na host i wykonaj `./hostweave upgrade`. Hosty aktualizuj po kolei.

## Usunięcie hosta

Najpierw przenieś instancje: `remove` zwalnia ich adresy, więc mogą je dostać inne.
Potem na innym hoście wykonaj `hostweave remove dom`, a na usuwanym `hostweave leave`. Drugie polecenie zatrzymuje usługi
i usuwa klucze, interfejsy oraz zaporę. Sieci `net0` i `pub0`, adres webui i pliki programu zostają, bo korzysta z nich
Incus. Po `leave` host może wrócić z nowym zaproszeniem.

## Pliki

Wszystko jest w `/opt/hostweave`, a w systemie są tylko linki. Katalog musi leżeć na głównym systemie plików,
bo usługi startują przed dodatkowymi dyskami.

- `bin/hostweave` - program; link `/usr/local/bin/hostweave`
- `data/` - klucz hosta, wspólny sekret, rejestr adresów i ustawienia panelu, dostępne tylko dla roota
- `etc/bird.conf` - generowany; link `/etc/bird/bird.conf`, obok poprzednia wersja `bird.conf.przed-hostweave`
- `etc/sysctl.conf` - link `/etc/sysctl.d/99-hostweave.conf`; dzięki niemu Incus startuje także bez sieci Hostweave
- `systemd/` - usługi `hostweave` i `hostweave-net`; linki w `/etc/systemd/system/`
