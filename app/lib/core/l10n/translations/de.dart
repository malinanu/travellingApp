import '../app_strings.dart';
import 'package:spotto/core/brand.g.dart';

class DeStrings implements AppStrings {
  const DeStrings();

  // ── Common ──────────────────────────────────────────────────────────────
  @override
  String get save => 'Speichern';
  @override
  String get saved => 'Gespeichert';
  @override
  String get cancel => 'Abbrechen';
  @override
  String get next => 'Weiter';
  @override
  String get back => 'Zurück';
  @override
  String get close => 'Schließen';
  @override
  String get done => 'Fertig';
  @override
  String get continueText => 'Weiter';
  @override
  String get getStarted => 'Los geht\'s!';
  @override
  String get dismiss => 'Schließen';
  @override
  String get retry => 'Nochmal versuchen';
  @override
  String get search => 'Suchen';
  @override
  String get loading => 'Gleich da...';
  @override
  String get error => 'Fehler aufgetreten';
  @override
  String get somethingWentWrong => 'Da ist leider etwas schiefgelaufen';
  @override
  String get delete => 'Löschen';
  @override
  String get edit => 'Bearbeiten';
  @override
  String get viewAll => 'Alle anzeigen';

  // ── Language Selection ──────────────────────────────────────────────────
  @override
  String get language => 'Sprache';
  @override
  String get chooseLanguageTitle => 'Wähle deine Sprache';
  @override
  String get chooseLanguageSubtitle => 'In welcher Sprache möchtest du $kBrandName nutzen?';
  @override
  String get changeLanguage => 'Sprache ändern';

  // ── Navigation ──────────────────────────────────────────────────────────
  @override
  String get navDiscover => 'Entdecken';
  @override
  String get navSpots => 'Orte';
  @override
  String get navStories => 'Geschichten';
  @override
  String get navTrip => 'Reise';

  // ── Discover ────────────────────────────────────────────────────────────
  @override
  String get goodMorning => 'Guten Morgen';
  @override
  String get goodAfternoon => 'Schönen Nachmittag';
  @override
  String get goodEvening => 'Guten Abend';
  @override
  String get searchPlaceholder => 'Orte, Cafés, Strände finden...';
  @override
  String get recommendedForYou => 'Für dich ausgewählt';
  @override
  String get currentVibe => 'Vibe vor Ort';
  @override
  String get dailyQuest => 'Tages-Challenge';
  @override
  String get checkIn => 'Check-in';
  @override
  String get checkedIn => 'Eingecheckt';

  // ── Categories & Spots ──────────────────────────────────────────────────
  @override
  String get categoryCafes => 'Cafés';
  @override
  String get categoryStays => 'Unterkünfte';
  @override
  String get categorySights => 'Highlights';
  @override
  String get categorySurf => 'Surfen';
  @override
  String get categoryCulture => 'Kultur';
  @override
  String get categoryNightlife => 'Nachtleben';
  @override
  String get openNow => 'Jetzt geöffnet';
  @override
  String get closed => 'Geschlossen';
  @override
  String distanceAway(String distance) => '$distance entfernt';
  @override
  String get filters => 'Filter';
  @override
  String get allRegions => 'Alle Regionen';

  // ── Stories & Audio ─────────────────────────────────────────────────────
  @override
  String get audioGuides => 'Audio-Guides';
  @override
  String get listen => 'Anhören';
  @override
  String get playing => 'Wird abgespielt';
  @override
  String get paused => 'Pausiert';
  @override
  String get readStory => 'Story lesen';

  // ── Trip ────────────────────────────────────────────────────────────────
  @override
  String get myTrip => 'Meine Reise';
  @override
  String get planATrip => 'Trip planen';
  @override
  String dayNumber(int number) => 'Tag $number';
  @override
  String get addStop => 'Stopp hinzufügen';
  @override
  String get directions => 'Route anzeigen';

  // ── Local Guide ─────────────────────────────────────────────────────────
  @override
  String get localGuide => 'Local Guide';
  @override
  String tunedFor(String style) => 'Passend zu deinem Style ($style)';
  @override
  String get askYourLocalFriend => 'Frag deinen Local Guide...';
  @override
  String get giveMeMoreOptions => 'Zeig mir andere Ideen';
  @override
  String get planATripWithThese => 'Trip mit diesen Orten planen';
  @override
  String get clearChat => 'Chat leeren';
  @override
  String get chatCleared => 'Chatverlauf gelöscht';
  @override
  String get summarize => 'Zusammenfassung';

  // ── Offers & Deals ──────────────────────────────────────────────────────
  @override
  String get activeOffer => 'Dein Angebot';
  @override
  String get claimOffer => 'Angebot sichern';
  @override
  String get claimed => 'Gesichert';
  @override
  String get showAtCounter => 'An der Kasse vorzeigen';
  @override
  String get hideQrCode => 'QR-Code verbergen';
  @override
  String get tapToShowQr => 'QR-Code anzeigen';
  @override
  String get markAsUsed => 'Eingelöst';
  @override
  String get offerUsedPerk => 'Angebot eingelöst! Viel Spaß damit.';
  @override
  String get markAsUsedTitle => 'Als eingelöst markieren?';
  @override
  String get markAsUsedConfirm => 'Ja, als eingelöst markieren';
  @override
  String get dismissOfferTitle => 'Angebot verwerfen?';
  @override
  String get rateAgainIn15Minutes => 'Du kannst diesen Ort in 15 Minuten wieder bewerten';

  // ── Profile & Settings ──────────────────────────────────────────────────
  @override
  String get profile => 'Profil';
  @override
  String get travelStyle => 'Dein Stil';
  @override
  String get interests => 'Deine Interessen';
  @override
  String get notifications => 'Benachrichtigungen';
  @override
  String get account => 'Konto';
  @override
  String get myBookings => 'Meine Buchungen';
  @override
  String get myBookingsSubtitle => 'Kommende & vergangene Buchungen';
  @override
  String get passwordAndSecurity => 'Passwort & Sicherheit';
  @override
  String get passwordAndSecuritySubtitle => 'Passwort ändern, 2FA';
  @override
  String get savedPayment => 'Zahlungsmethoden';
  @override
  String get privacy => 'Datenschutz';
  @override
  String get privacySubtitle => 'Standort & geteilte Daten';
  @override
  String get helpAndSupport => 'Hilfe & Kontakt';
  @override
  String get logOut => 'Abmelden';

  // ── Auth & Onboarding ───────────────────────────────────────────────────
  @override
  String get welcomeTitle => 'Willkommen bei $kBrandName';
  @override
  String get welcomeSubtitle => 'Der richtige Ort für jetzt, ganz in deiner Nähe';
  @override
  String get signIn => 'Anmelden';
  @override
  String get createAccount => 'Konto erstellen';
  @override
  String get emailAddress => 'E-Mail-Adresse';
  @override
  String get password => 'Passwort';
  @override
  String get fullName => 'Vollständiger Name';
  @override
  String get continueWithEmail => 'Weiter mit E-Mail';
  @override
  String get tellUsYourTravelStyle => 'Wie reist du am liebsten?';

  // ── Bookings, payments & experiences ─────────────────────────────────────
  @override
  String get bookHeading => 'Buchen';
  @override
  String get partySizeLabel => 'Personen';
  @override
  String get guestsLabel => 'Gäste';
  @override
  String get quantityLabel => 'Anzahl';
  @override
  String get checkInLabel => 'Check-in';
  @override
  String get checkOutLabel => 'Check-out';
  @override
  String get selectDateLabel => 'Wählen';
  @override
  String get noAvailabilityThisDay => 'An diesem Tag nichts frei';
  @override
  String get couldNotLoadAvailability => 'Verfügbarkeit konnte nicht geladen werden';
  @override
  String get noUpcomingDates => 'Keine kommenden Termine';
  @override
  String spotsLeft(int n) => 'noch $n';
  @override
  String get bookFree => 'Kostenlos buchen';
  @override
  String bookAndPay(String amount) => 'Buchen & $amount zahlen';
  @override
  String bookingTitle(String type) => switch (type) {
        'table' => 'Tisch reservieren',
        'rental' => 'Mieten',
        'stay' => 'Zimmer buchen',
        'session' => 'Termin buchen',
        'experience' || 'event' => 'Platz buchen',
        _ => 'Buchen',
      };
  @override
  String get noPaymentNeeded => 'Keine Zahlung nötig. Komm einfach pünktlich.';
  @override
  String get dateLabel => 'Datum';
  @override
  String get timeLabel => 'Uhrzeit';
  @override
  String get todayLabel => 'Heute';
  @override
  String get tomorrowLabel => 'Morgen';
  @override
  String get pickTimeHint => 'Wähle eine Uhrzeit';
  @override
  String get payWithLabel => 'Bezahlen mit';
  @override
  String chargedInCurrency(String currency) => 'Abgerechnet in $currency zum heutigen Kurs. Deine Bank kann eigene Gebühren berechnen.';
  @override
  String chargedAs(String amount) => 'Dir werden $amount berechnet';
  @override
  String get bookingInProgress => 'Wird gebucht…';
  @override
  String get priceFree => 'Kostenlos';
  @override
  String pricePerPerson(String amount) => '$amount pro Person';
  @override
  String pricePerBooking(String amount) => '$amount pro Buchung';
  @override
  String pricePerNight(String amount) => '$amount pro Nacht';
  @override
  String get totalLabel => 'Gesamt';
  @override
  String freeCancellationUntil(int hours) => 'Kostenlos stornierbar bis $hours Std. vorher';
  @override
  String lateCancelRefund(int pct) => 'Danach $pct % zurück';
  @override
  String get lateCancelNoRefund => 'Danach keine Erstattung';
  @override
  String get meetingPointLabel => 'Treffpunkt';
  @override
  String get bookedShowAtCheckIn => 'Gebucht: beim Check-in vorzeigen';
  @override
  String get reserveToUnlock => 'Reservieren zum Freischalten';
  @override
  String dealStartsAt(String when) => 'Ab $when';
  @override
  String get couponShowBeforeBill => 'Zeig diesen Code, bevor du nach der Rechnung fragst.';
  @override
  String couponUseBy(String when) => 'Gültig bis $when';
  @override
  String get couponConfirmed => 'Bestätigt';
  @override
  String get couponConfirmedNote => 'Dein Besuch ist bestätigt. Viel Spaß mit dem Angebot!';
  @override
  String get loyaltyCardTitle => 'Treuekarte';
  @override
  String loyaltyStamps(int stamps, int needed) => '$stamps von $needed Stempeln';
  @override
  String loyaltyReward(String reward) => 'Belohnung: $reward';
  @override
  String loyaltyRewardReady(String reward) => 'Belohnung bereit: $reward';
  @override
  String get loyaltyShowCard => 'Karte zeigen';
  @override
  String get loyaltyScanHint => 'Zeig das dem Personal für einen Stempel. Der Code ändert sich alle paar Minuten, ein Screenshot funktioniert nicht.';
  @override
  String get loyaltyRewardHint => 'Zeig das dem Personal, wenn du deine Belohnung bekommst.';
  @override
  String get loyaltyStampAdded => 'Stempel hinzugefügt!';
  @override
  String get loyaltyRewardGiven => 'Viel Spaß mit deiner Belohnung!';
  @override
  String get loyaltySignIn => 'Melde dich an, um Stempel zu sammeln.';
  @override
  String dealDailyHours(String hours) => 'Täglich $hours';
  @override
  String get dealReserveHint => 'Buche unten, um dieses Angebot freizuschalten. Den Code bekommst du mit deiner Buchung.';
  @override
  String get bookingDealCode => 'Angebotscode: zum Einlösen vorzeigen';
  @override
  String get bookingDealPending => 'Dein Angebotscode kommt, sobald die Buchung bestätigt ist.';
  @override
  String get bookingDealUsed => 'Angebot eingelöst';
  @override
  String get dealReserveUnavailable => 'Die Buchung für dieses Angebot ist gerade nicht möglich. Schau bald wieder vorbei.';
  @override
  String partyOf(int n) => '$n Personen';
  @override
  String get payTitle => 'Zahlung abschließen';
  @override
  String payHeldUntil(String time) => 'Dein Platz ist bis $time reserviert';
  @override
  String get paySecurely => 'Sicher bezahlen';
  @override
  String payWithSavedCard(String card) => 'Mit $card bezahlen';
  @override
  String get payAnotherWay => 'Anders bezahlen';
  @override
  String get payWaiting => 'Warten auf deine Zahlung…';
  @override
  String get payExpired => 'Die Reservierung ist abgelaufen, bevor die Zahlung ankam. Buche neu, um eine Zeit zu wählen.';
  @override
  String get payNotYet => 'Die Zahlung ist noch nicht eingegangen.';
  @override
  String get payAgain => 'Erneut bezahlen';
  @override
  String get payCardNote => 'Du zahlst auf der Seite des Zahlungsanbieters. $kBrandName sieht deine Kartendaten nie.';
  @override
  String get couldNotOpenPayment => 'Zahlungsseite konnte nicht geöffnet werden';
  @override
  String get upcomingSection => 'Anstehend';
  @override
  String get pastSection => 'Vergangen';
  @override
  String get noBookingsYet => 'Noch keine Buchungen';
  @override
  String get noBookingsHint => 'Buche einen Tisch, einen Kurs, einen Abend oder ein Erlebnis auf der Seite eines Ortes.';
  @override
  String get completePayment => 'Zahlung abschließen';
  @override
  String get cancelBookingAction => 'Buchung stornieren';
  @override
  String get cancellingBooking => 'Wird storniert…';
  @override
  String get cancelBookingTitle => 'Diese Buchung stornieren?';
  @override
  String refundFullBack(String amount) => 'Du bekommst $amount zurück.';
  @override
  String refundPartBack(String refund, String paid) => 'Du bekommst $refund von $paid zurück.';
  @override
  String get refundNone => 'Die Erstattungsfrist ist vorbei, es wird nichts erstattet.';
  @override
  String get keepBooking => 'Behalten';
  @override
  String get confirmCancelBooking => 'Ja, stornieren';
  @override
  String cancelledWithRefund(String amount) => 'Storniert. $amount ist auf dem Weg zu dir.';
  @override
  String get bookingCancelled => 'Buchung storniert.';
  @override
  String refundedAmount(String amount) => '$amount erstattet';
  @override
  String paidAmount(String amount) => '$amount bezahlt';
  @override
  String get statusAwaitingPayment => 'Zahlung ausstehend';
  @override
  String get statusConfirmed => 'Bestätigt';
  @override
  String get statusCancelled => 'Storniert';
  @override
  String get statusCompleted => 'Erledigt';
  @override
  String get statusNoShow => 'Nicht erschienen';
  @override
  String get statusExpired => 'Abgelaufen';
  @override
  String get experiencesTitle => 'Erlebnisse & Events';
  @override
  String get experiencesSubtitle => 'Kurse, Abende und Unternehmungen in deiner Nähe';
  @override
  String get experiencesEmpty => 'Hier gibt es noch nichts zu buchen. Schau bald wieder vorbei.';
  @override
  String get allCategoriesFilter => 'Alle';
  @override
  String nextDateLabel(String date) => 'Nächster Termin: $date';
  @override
  String get localHostBadge => 'Einheimischer Gastgeber';
  @override
  String get experiencesEntrySubtitle => 'Kurse, Live-Musik, Food-Walks, Abende…';
  @override
  String get payAtCheckoutTitle => 'Du zahlst beim Bezahlen';
  @override
  String get payAtCheckoutBody => 'Bei kostenpflichtigen Buchungen zahlst du auf der sicheren Seite des Zahlungsanbieters. $kBrandName speichert keine Karten.';

  // ── Today's plan & vibe circle ─────────────────────────────────────────────
  @override
  String get planQuestionToday => 'Was ist heute der Plan?';
  @override
  String get planQuestionTonight => 'Was ist heute Abend der Plan?';
  @override
  String get planQuestionHint => 'Wähle etwas aus und wir zeigen passende Orte in deiner Nähe.';
  @override
  String get planSomethingElse => 'Etwas anderes';
  @override
  String get planSkipToday => 'Heute nicht';
  @override
  String get planClear => 'Heutigen Plan löschen';
  @override
  String planChipToday(String plan) => 'Heute: $plan';
  @override
  String planChipTonight(String plan) => 'Heute Abend: $plan';
  @override
  String get occDrinksFriends => 'Drinks mit Freunden';
  @override
  String get occDinnerDate => 'Dinner-Date';
  @override
  String get occFamilyDinner => 'Familienessen';
  @override
  String get occCoffeeWork => 'Kaffee & Arbeiten';
  @override
  String get occLiveMusic => 'Livemusik & Events';
  @override
  String get occExplore => 'Entdecken & Sehenswertes';
  @override
  String get refineLiveMusic => 'Livemusik';
  @override
  String get refineCocktails => 'Cocktails';
  @override
  String get refineDeals => 'Angebote';
  @override
  String get refineSeaView => 'Meerblick';
  @override
  String get refineRomantic => 'Romantisch';
  @override
  String get refineKidFriendly => 'Kinderfreundlich';
  @override
  String get refineLocalFood => 'Lokales Essen';
  @override
  String get refineWorkFriendly => 'Zum Arbeiten';
  @override
  String get refineStrongWifi => 'Schnelles WLAN';
  @override
  String get refineOpenNow => 'Jetzt geöffnet';
  @override
  String get refineHiddenGems => 'Geheimtipps';
  @override
  String vibeMatchCount(int n) => '$n Orte passen zu deinem Vibe';
  @override
  String get vibeOneMatch => '1 Ort passt zu deinem Vibe';
  @override
  String vibeNoMatches(int km) => 'Keine passenden Orte im Umkreis von $km km';
  @override
  String vibeWithin(int km, String when) => 'Im Umkreis von $km km · $when';
  @override
  String vibeMatchLine(int pct, String km) => '$pct % Vibe-Match · $km km';
  // Match labels on result cards (spec section 8: 85+, 70–84, 55–69, under 55).
  @override
  String get matchLabelGreat => 'Sehr gute Übereinstimmung';
  @override
  String get matchLabelGood => 'Gute Übereinstimmung';
  @override
  String get matchLabelWorthALook => 'Einen Blick wert';
  @override
  String get matchLabelClosest => 'Nächstbeste Option';
  @override
  String vibeTryWider(int km) => '$km km versuchen';
  @override
  String get vibeChangePlan => 'Plan ändern';
  @override
  String get vibeBestDeal => 'Bestes Angebot';
  @override
  String get vibeShowAll => 'Alle Orte zeigen';
  @override
  String get vibeOnlyMatches => 'Nur passende';
  @override
  String get vibeAroundMap => 'um die Kartenmitte';
  @override
  String get vibeTravelAlerts => 'Benachrichtige mich unterwegs bei passenden Orten';
  @override
  String get planReminderTitle => 'Pläne für heute Abend?';
  @override
  String get planReminderBody => 'Sag es uns und wir finden Orte in deiner Nähe.';
  @override
  String get planReminderSetting => 'Erinnerung für den Abend';
}
