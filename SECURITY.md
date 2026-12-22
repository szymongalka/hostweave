# Bezpieczeństwo

## Zgłaszanie luk

Nie opisuj luki w publicznym zgłoszeniu. Użyj w repozytorium na GitHubie opcji Security → Report a vulnerability.
Poprawki dostaje najnowsza wersja.

## Model zaufania

- Hosty jednej sieci ufają sobie nawzajem. Mają wspólny sekret, każdy może ogłosić dowolny adres i zmienić rejestr,
  a po pierwszym przenoszeniu host źródłowy ma pełny dostęp do Incusa na docelowym. Przejęcie jednego hosta zagraża
  całej sieci.
- Klienci WireGuard nie są zaufani. Ich dostęp ogranicza host, z którym są połączeni.
- Instancje w `net0` widzą się nawzajem, dopóki nie ograniczą ich ACL Incusa.
- Panel jest dla jednego administratora, który ma pełną kontrolę nad siecią.
- Klucz prywatny klienta powstaje w TUI, w poleceniu albo w przeglądarce i nie trafia do agenta.
