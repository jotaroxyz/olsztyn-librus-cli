# Librus – Frekwencja
Firefox, rozszerzenie tymczasowe (Manifest V3). Rozpakuj ZIP, otwórz about:debugging#/runtime/this-firefox, wybierz Załaduj tymczasowy dodatek i manifest.json. Otwórz zalogowany Librus, kliknij ikonę dodatku. Po restarcie Firefox dodatek tymczasowy trzeba załadować ponownie.

Kod: collect.js pobiera dane i mapuje nazwy, popup.js oblicza procent i renderuje tabelę, popup.css odpowiada za wygląd. Uprawnienia activeTab, scripting oraz dostęp wyłącznie do domeny synergia.edukacja.olsztyn.eu, zapytania GET do własnej instancji Librusa, bez zewnętrznych serwerów i zapisu tokenów. Nie udostępniaj nagłówków sesji. 

Domyślnie (obecności + spóźnienia)/(obecności + spóźnienia + nieobecności U i NU). Zwolnienia pominięte. Opcje w panelu pozwalają zmienić te założenia. Typ 100 uznano za obecność na podstawie testu użytkownika. Nazwy grupowane po nazwie, nie ID przedmiotu, ponieważ HTML nie zwraca ID przedmiotu. Konflikty nazw oznaczane jako nieznane. Wpisy o identycznym dniu, numerze i ID lekcji deduplikowane. Nieznane typy wyłączone z procentu. Dane API mogą nie obejmować wszystkich zrealizowanych zajęć, więc wynik nie jest oficjalny. Brakujące mapowania są pokazywane oddzielnie, nie usuwane. Nie testowano na żywej sesji Firefox.

1.0.1: bezwzględne adresy URL i dołączanie sesji przeglądarki.

1.0.2: pełny panel w osobnej karcie zamiast małego popupu. Pozostaw oryginalną kartę Librusa otwartą; przycisk Odśwież pobiera dane z tej karty.

1.0.3: zapytania GET wykonywane w kontekście MAIN oryginalnej karty Librusa, bez kopiowania cookies. Wymaga Firefox 128 lub nowszego. Jeśli HTTP 401 występuje również w konsoli strony, zaloguj się ponownie.


### 1.0.4
Zapytania przez `window.wrappedJSObject.fetch` z izolowanego skryptu Firefoxa. Uruchamiaj z zalogowanej karty widoku alternatywnego. Nie testowano na żywej sesji.
