<img src="logo.svg" alt="" width="64">

# Hostweave

[English](README.md)

Łączy samodzielne hosty Incus w jedną sieć. Instancje mają adresy ze wspólnej puli i zachowują je po przeniesieniu.

- Hosty z publicznym adresem, za NAT i za CGNAT. Hostweave potrzebuje z internetu tylko portów WireGuarda.
- Bez klastra Incusa i bez serwera głównego. Instancjami zarządzasz jak dotąd w webui Incusa.
- Klienci WireGuard z dostępem według grup, zapora hostów i wspólne ACL.
- Wszystkie hosty razem w jednym webui Incusa, jak w klastrze, choć każdy pozostaje niezależny.
- Jeden certyfikat otwiera webui Incusa na każdym hoście.
- Zmiana grup lub zapory cofa się sama, jeśli jej nie potwierdzisz.
- Jeden plik programu: agent, polecenia, TUI i opcjonalny panel WWW.

## Szybki start

Potrzebny jest Debian 13 na x86_64. Instalator doda brakujące pakiety, w tym Incusa.

Na pierwszym hoście, z publicznym adresem:

    curl -fsSL https://github.com/szymongalka/hostweave/releases/latest/download/install.sh | sudo sh

Kreator zada kilka pytań i przygotuje hosta, profil WireGuard oraz certyfikat do webui Incusa. Potem utwórz zaproszenie:

    sudo hostweave invite

Polecenie wypisze komendę do uruchomienia na kolejnym hoście.

Samo `hostweave` otwiera TUI. Pozostałe polecenia: `hostweave help`.

Wszystkie hosty muszą być zaufane. Zanim zaczniesz, przeczytaj [model zaufania](SECURITY.md#trust-model).

## Dokumentacja (po angielsku)

- [Instalacja, aktualizacja i pliki](docs/installation.md)
- [Klienci, grupy, certyfikaty i zapora](docs/access.md)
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
