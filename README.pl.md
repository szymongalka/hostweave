<p align="center"><img src="logo.svg" alt="" width="88"></p>
<h1 align="center">Hostweave</h1>
<p align="center">Jedna sieć dla samodzielnych hostów <a href="https://linuxcontainers.org/incus/">Incusa</a>, gdziekolwiek stoją.</p>
<p align="center">
  <a href="https://github.com/szymongalka/hostweave/actions/workflows/ci.yml"><img src="https://github.com/szymongalka/hostweave/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/szymongalka/hostweave/releases/latest"><img src="https://img.shields.io/github/v/release/szymongalka/hostweave" alt="Wydanie"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0--or--later-blue" alt="Licencja"></a>
</p>
<p align="center"><a href="README.md">English</a> · Polski</p>

Hostweave łączy serwer w centrum danych, maszynę w domu i drugą w biurze tak, że działające na nich kontenery i maszyny
wirtualne widzą się, jakby stały w jednym miejscu. Instancja dostaje adres niepowtarzalny w całej sieci i zachowuje go
po przeniesieniu na inny host.

![Pulpit panelu WWW z czterema hostami](docs/images/dashboard.png)

## Co potrafi

- **Działa za NAT-em.** Publiczny adres musi mieć tylko jeden host. Pozostałe same znajdują bezpośrednią drogę do siebie, także gdy
  oba są za NAT-em albo zmieniają im się adresy. Gdy to niemożliwe, ruch idzie przez inny host.
- **Bez klastra i bez serwera głównego.** Każdy host działa sam, gdy inne leżą, więc nie ma kworum, które można stracić.
- **Adresy wędrują z instancją.** `hostweave move web fra` przenosi instancję razem z danymi i adresem.
- **Wszystkie hosty w jednym webui Incusa**, jak w klastrze, choć każdy pozostaje niezależny.
- **Dostęp dla ludzi.** Profile WireGuard na laptopy i telefony oraz grupy określające, dokąd kto ma dostęp.
- **Zapora hostów i wspólne ACL**, takie same na każdym hoście.
- **Bezpieczne zmiany.** Zmiana grup lub zapory cofa się sama, jeśli jej nie potwierdzisz, więc nie odetniesz sobie dostępu.
- **Jeden plik programu**: agent, polecenia, interfejs tekstowy i opcjonalny panel WWW, po polsku i angielsku.

## Szybki start

Potrzebny jest Debian 13 na x86_64 i jeden host z publicznym adresem. Instalator doda brakujące pakiety, w tym Incusa.

**1. Pierwszy host**, ten z publicznym adresem i otwartymi portami UDP 51820 i 51821:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh

Kreator zada kilka pytań i przygotuje sieć, profil WireGuard dla Twojego komputera oraz certyfikat do webui Incusa.

**2. Kolejne hosty.** Utwórz zaproszenie i uruchom na nowym hoście polecenie, które wypisze:

    sudo hostweave invite

**3. Instancje.** Twórz je jak zwykle, w sieci `net0`, która na nowym Incusie jest domyślna:

    incus launch images:debian/13 web
    hostweave status
    hostweave move web home

Samo `hostweave` otwiera interfejs tekstowy, a `hostweave help` wypisuje polecenia.

> [!IMPORTANT]
> Wszystkie hosty muszą być zaufane: root na jednym oznacza kontrolę nad wszystkimi. Najpierw przeczytaj [model zaufania](SECURITY.md#trust-model).

## Jak to działa

```mermaid
flowchart LR
  subgraph home [Dom, za NAT-em]
    h[host] --- hi([backups])
  end
  subgraph dc [Centrum danych, adres publiczny]
    w[host] --- wi([database])
  end
  subgraph office [Biuro, za NAT-em]
    o[host] --- oi([git])
  end
  h <-->|WireGuard| w
  w <-->|WireGuard| o
  h <-->|WireGuard, bezpośrednio| o
```

Każde dwa hosty łączy szyfrowany tunel WireGuard. BIRD wymienia trasy do instancji, osobną dla każdej, dlatego adres może się
przenieść. Agent to wszystko ustawia i pilnuje, żeby hosty były zgodne, ale sam nie przenosi ruchu: gdy się zatrzyma albo jest
aktualizowany, sieć działa dalej. Więcej w opisie [architektury](docs/architecture.md).

## Ograniczenia

- Hosty działają na Debianie 13 na x86_64, z Incusem 7.2 lub nowszym.
- Sieć między instancjami używa IPv4.
- Przenoszenie zatrzymuje instancję na czas kopiowania. Nie ma migracji na żywo ani wspólnego magazynu danych.
- Panel jest dla jednego administratora, który ma pełną kontrolę nad siecią.

## Dokumentacja (po angielsku)

| | |
|---|---|
| [Instalacja](docs/installation.md) | wymagania, hosty za NAT-em, nazwy domenowe, aktualizacja, usuwanie, pliki |
| [Dostęp i zapora](docs/access.md) | klienci WireGuard, grupy, certyfikaty, zapora, ACL |
| [Panel WWW](docs/panel.md) | włączanie, logowanie, wszystkie hosty w jednym webui |
| [Architektura](docs/architecture.md) | zasada działania, adresy, porty, kod |
| [Bezpieczeństwo](SECURITY.md) | model zaufania, zgłaszanie luk |
| [Zmiany](CHANGELOG.md) | co nowego w wersjach |

## Praca nad kodem

Potrzebne są Go 1.27, Node.js 22 lub nowszy i `make`:

    make          # panel i program, w dist/hostweave
    make test     # testy jednostkowe
    make lab      # cztery prawdziwe hosty z kontenerów Incusa: dołączanie, NAT, przenoszenie, awarie, aktualizacja

Zobacz [zasady współpracy](CONTRIBUTING.md).

## Licencja

GNU AGPL w wersji 3 lub nowszej (`AGPL-3.0-or-later`), zobacz [LICENSE](LICENSE).
Kto udostępnia innym zmienioną wersję, także przez sieć, musi dać im jej kod źródłowy.

Hostweave to niezależny projekt, niezwiązany z twórcami Incusa.
