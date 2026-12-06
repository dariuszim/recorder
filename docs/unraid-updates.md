# Aktualizacje z GitHuba w Unraid

## Jednorazowe przełączenie istniejącego kontenera

W panelu Unraid wybierz **Docker → vodrecorder-local → Edit**.
Zmień pole **Repository** na:

```text
ghcr.io/dariuszim/recorder-local:latest
```

W Advanced View możesz ustawić **Registry URL** na:

```text
https://github.com/dariuszim/recorder/pkgs/container/recorder-local
```

Kliknij **Apply**. Unraid pobierze obraz i odtworzy kontener z zapisanej
konfiguracji. Nie usuwaj kontenera ani jego wolumenów.

Zachowaj nazwę `vodrecorder-local`, obecne mapowanie portu 18080 → 8080,
ścieżkę `/config` → `/mnt/user/appdata/recorder-local`, dotychczasowe mapowanie
`/recordings` i nazwany wolumen `recorder-local-cache` → `/cache`. Nie zmieniaj
parametrów użytkownika, strefy czasowej i zabezpieczeń kontenera.

Adres panelu z obecnej konfiguracji to `http://IP_UNRAID:18080`.
Stary kontener na zrzucie nazywa się **VodLabs-Recorder** (istotna jest wielkość
liter). Przy imporcie konfiguracji użyj więc STARY="VodLabs-Recorder" oraz
NOWY="vodrecorder-local". Samo przełączenie obrazu nie importuje plików starej
instancji; zachowuje konfigurację już zapisaną w nowym `/config`.

## Kolejne aktualizacje — bez terminala

1. Zmiany trafiają na gałąź **local-unraid** w tym repozytorium.
2. GitHub Actions automatycznie uruchamia **Build and publish Unraid image**.
3. Po pomyślnych testach opublikowany zostaje nowy obraz z tagiem **latest**.
4. W Unraid wybierz **Docker → Check for Updates**, a potem **Update** przy
   `vodrecorder-local`.

Możesz też ręcznie uruchomić przebudowę w GitHubie:
**Actions → Build and publish Unraid image → Run workflow → local-unraid**.
Poczekaj na zielony wynik zadania **Publish Unraid image**, a dopiero potem
sprawdzaj aktualizacje w Unraid. Ten proces aktualizuje kod tego forka;
nie pobiera automatycznie zmian z repozytorium VodLabs.

Aktualizacja pobiera obraz z GitHub Container Registry. Sama aplikacja nadal
sprawdza tylko Twoje kanały lokalnie i nie włącza usługi VodLabs ani telemetrii.
Unraid na krótko zatrzymuje kontener podczas aktualizacji. Najlepiej robić to,
gdy nic się nie nagrywa.

## Pierwsza publikacja pakietu

GitHub tworzy nowy pakiet jako prywatny, nawet gdy kod repozytorium jest
publiczny. Żeby Unraid mógł pobierać go bez logowania, po pierwszej publikacji
otwórz **Packages → recorder-local → Package settings → Change visibility →
Public** na swoim koncie GitHub. To ustawienie dotyczy obrazu z publicznego
kodu; ustawienia NAS i nagrania nie są częścią obrazu. Robi się to tylko raz.

Dokumentacja:
[GitHub Container Registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry),
[zarządzanie kontenerami w Unraid](https://docs.unraid.net/go/docker-management/).

## Powrót do poprzedniego obrazu

Każda publikacja zachowuje tag `build-N-A` (numer uruchomienia i próby) oraz
`sha-PEŁNY_SHA_COMMITU`. Znajdziesz je w podsumowaniu zakończonego uruchomienia
Actions i na stronie pakietu.

Aby wrócić do wcześniejszego obrazu, w **Edit → Repository** wpisz np.
`ghcr.io/dariuszim/recorder-local:build-N-A`, podstawiając rzeczywisty starszy
tag, i kliknij **Apply**. Następnie możesz wrócić do `:latest`.

Powrót do starszego obrazu nie cofa zmian w danych. Przed większą aktualizacją
wykonaj kopię folderu `/config` przez używane narzędzie do kopii appdata.

## Gdy nadal widać „not available”

Sprawdź, czy Repository ma dokładnie wartość GHCR podaną wyżej, pakiet jest
publiczny, a publikacja w Actions zakończyła się pomyślnie. Lokalny tag
`recorder-local:latest` nie ma zdalnego rejestru do sprawdzania aktualizacji.
Jeśli poprawny obraz został już opublikowany, a status nadal jest stary,
użyj w Advanced View opcji **Force Update**.
