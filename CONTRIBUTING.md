# Współpraca

    make test    # gofmt, vet i testy
    make         # panel i program dla linux/amd64

Sam interfejs panelu, na przykładowych danych i bez agenta, uruchomisz przez `cd web && npm run dev`.
Program i testy działają także bez zbudowanego panelu.

## Zasady

- Wybieraj najprostsze rozwiązanie. Nowa zależność, opcja lub warstwa musi mieć konkretny powód.
- Zmiana zachowania ma test. Zmianę w sieci lub zaporze sprawdź też na hostach testowych.
- Nowa wersja musi rozumieć stan i komunikaty poprzedniej, bo hosty aktualizuje się po kolei.
- Commit robi jedną rzecz, a jego tytuł jest po angielsku, w trybie rozkazującym.

## Dane w repozytorium

W kodzie, testach i zrzutach ekranu używaj tylko domeny `example.com` i adresów z zakresów dokumentacyjnych
(192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24). Własna domena, hosty, konta i klucze należą do konfiguracji na hoście,
nigdy do repozytorium.

Zgłaszając zmianę, zgadzasz się na licencję AGPL-3.0-or-later.
