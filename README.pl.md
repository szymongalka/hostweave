<img src="logo.svg" alt="" width="64">

# Hostweave

[English](README.md)

Łączy samodzielne hosty Incus w jedną sieć. Instancje mają adresy ze wspólnej puli i zachowują je po przeniesieniu.

- Hosty z publicznym adresem, za NAT i za CGNAT. Hostweave potrzebuje z internetu tylko portów WireGuarda.
- Bez klastra Incusa i bez serwera głównego. Instancjami zarządzasz jak dotąd w webui Incusa.
- Klienci WireGuard z dostępem według grup, zapora hostów i wspólne ACL.
- Zmiana grup lub zapory cofa się sama, jeśli jej nie potwierdzisz.
- Jeden plik programu: agent, polecenia, TUI i opcjonalny panel WWW.

## Szybki start

Potrzebny jest Debian 13, Incus 7.2 lub nowszy oraz pakiety `bird2 wireguard-tools nftables`.

Na pierwszym hoście, z publicznym adresem:

    ./hostweave init --name waw --endpoint 203.0.113.5
    hostweave invite

Na każdym kolejnym:

    ./hostweave join TOKEN --name dom

Samo `hostweave` otwiera TUI. Pozostałe polecenia: `hostweave help`.

Wszystkie hosty muszą być zaufane. Zanim zaczniesz, przeczytaj [model zaufania](SECURITY.md#trust-model).

## Dokumentacja (po angielsku)

- [Instalacja, aktualizacja i pliki](docs/installation.md)
- [Klienci, grupy i zapora](docs/access.md)
- [Panel WWW](docs/panel.md)
- [Architektura](docs/architecture.md)
- [Współpraca](CONTRIBUTING.md) i [zgłaszanie luk](SECURITY.md)

## Budowanie

Potrzebne są Go 1.27, Node.js 22 lub nowszy i `make`:

    make

Program powstaje w `dist/hostweave`.

## Licencja

GNU AGPL w wersji 3 lub nowszej (`AGPL-3.0-or-later`), zobacz [LICENSE](LICENSE).
Kto udostępnia innym zmienioną wersję, także przez sieć, musi dać im jej kod źródłowy.

Hostweave to niezależny projekt, niezwiązany z twórcami Incusa.
