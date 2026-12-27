import '../app_strings.dart';
import 'package:spotto/core/brand.g.dart';

class FrStrings implements AppStrings {
  const FrStrings();

  // ── Common ──────────────────────────────────────────────────────────────
  @override
  String get save => 'Enregistrer';
  @override
  String get saved => 'Enregistré';
  @override
  String get cancel => 'Annuler';
  @override
  String get next => 'Suivant';
  @override
  String get back => 'Retour';
  @override
  String get close => 'Fermer';
  @override
  String get done => 'Terminé';
  @override
  String get continueText => 'Continuer';
  @override
  String get getStarted => 'C\'est parti !';
  @override
  String get dismiss => 'Ignorer';
  @override
  String get retry => 'Réessayer';
  @override
  String get search => 'Rechercher';
  @override
  String get loading => 'Chargement...';
  @override
  String get error => 'Oups, une erreur est survenue';
  @override
  String get somethingWentWrong => 'Un petit souci est survenu';
  @override
  String get delete => 'Supprimer';
  @override
  String get edit => 'Modifier';
  @override
  String get viewAll => 'Tout voir';

  // ── Language Selection ──────────────────────────────────────────────────
  @override
  String get language => 'Langue';
  @override
  String get chooseLanguageTitle => 'Choisissez votre langue';
  @override
  String get chooseLanguageSubtitle => 'Sélectionnez votre langue préférée pour $kBrandName';
  @override
  String get changeLanguage => 'Changer de langue';

  // ── Navigation ──────────────────────────────────────────────────────────
  @override
  String get navDiscover => 'Découvrir';
  @override
  String get navSpots => 'Lieux';
  @override
  String get navStories => 'Histoires';
  @override
  String get navTrip => 'Voyage';

  // ── Discover ────────────────────────────────────────────────────────────
  @override
  String get goodMorning => 'Bonjour';
  @override
  String get goodAfternoon => 'Bon après-midi';
  @override
  String get goodEvening => 'Bonsoir';
  @override
  String get searchPlaceholder => 'Rechercher un lieu, un café, une plage...';
  @override
  String get recommendedForYou => 'Spécialement pour vous';
  @override
  String get currentVibe => 'Ambiance du lieu';
  @override
  String get dailyQuest => 'Défi du jour';
  @override
  String get checkIn => 'Check-in';
  @override
  String get checkedIn => 'Enregistré sur place';

  // ── Categories & Spots ──────────────────────────────────────────────────
  @override
  String get categoryCafes => 'Cafés';
  @override
  String get categoryStays => 'Hébergements';
  @override
  String get categorySights => 'Incontournables';
  @override
  String get categorySurf => 'Surf';
  @override
  String get categoryCulture => 'Culture';
  @override
  String get categoryNightlife => 'Vie nocturne';
  @override
  String get openNow => 'Ouvert';
  @override
  String get closed => 'Fermé';
  @override
  String distanceAway(String distance) => 'À $distance';
  @override
  String get filters => 'Filtres';
  @override
  String get allRegions => 'Toutes les régions';

  // ── Stories & Audio ─────────────────────────────────────────────────────
  @override
  String get audioGuides => 'Guides audio';
  @override
  String get listen => 'Écouter';
  @override
  String get playing => 'En lecture';
  @override
  String get paused => 'En pause';
  @override
  String get readStory => 'Lire l\'histoire';

  // ── Trip ────────────────────────────────────────────────────────────────
  @override
  String get myTrip => 'Mon Voyage';
  @override
  String get planATrip => 'Créer un voyage';
  @override
  String dayNumber(int number) => 'Jour $number';
  @override
  String get addStop => 'Ajouter une étape';
  @override
  String get directions => 'Itinéraire';

  // ── Local Guide ─────────────────────────────────────────────────────────
  @override
  String get localGuide => 'Guide Local';
  @override
  String tunedFor(String style) => 'Adapté à votre style $style';
  @override
  String get askYourLocalFriend => 'Posez une question à votre guide...';
  @override
  String get giveMeMoreOptions => 'Donne-moi d\'autres idées';
  @override
  String get planATripWithThese => 'Créer un voyage avec ces lieux';
  @override
  String get clearChat => 'Effacer l\'échange';
  @override
  String get chatCleared => 'Historique effacé';
  @override
  String get summarize => 'Résumé';

  // ── Offers & Deals ──────────────────────────────────────────────────────
  @override
  String get activeOffer => 'Bon plan disponible';
  @override
  String get claimOffer => 'Profiter de l\'offre';
  @override
  String get claimed => 'Offre activée';
  @override
  String get showAtCounter => 'Présentez à la caisse';
  @override
  String get hideQrCode => 'Masquer le QR code';
  @override
  String get tapToShowQr => 'Afficher le QR code';
  @override
  String get markAsUsed => 'Déjà utilisé';
  @override
  String get offerUsedPerk => 'Offre utilisée ! Bon shopping.';
  @override
  String get markAsUsedTitle => 'Marquer comme utilisée ?';
  @override
  String get markAsUsedConfirm => 'Oui, marquer comme utilisée';
  @override
  String get dismissOfferTitle => 'Ignorer cette offre ?';
  @override
  String get rateAgainIn15Minutes => 'Vous pourrez à nouveau noter ce lieu dans 15 minutes';

  // ── Profile & Settings ──────────────────────────────────────────────────
  @override
  String get profile => 'Profil';
  @override
  String get travelStyle => 'Votre style';
  @override
  String get interests => 'Ce que vous aimez';
  @override
  String get notifications => 'Notifications';
  @override
  String get account => 'Compte';
  @override
  String get myBookings => 'Mes réservations';
  @override
  String get myBookingsSubtitle => 'Réservations passées et à venir';
  @override
  String get passwordAndSecurity => 'Mot de passe et sécurité';
  @override
  String get passwordAndSecuritySubtitle => 'Changer le mot de passe, 2FA';
  @override
  String get savedPayment => 'Moyens de paiement';
  @override
  String get privacy => 'Confidentialité';
  @override
  String get privacySubtitle => 'Partage de votre position et données';
  @override
  String get helpAndSupport => 'Aide et contact';
  @override
  String get logOut => 'Se déconnecter';

  // ── Auth & Onboarding ───────────────────────────────────────────────────
  @override
  String get welcomeTitle => 'Bienvenue sur $kBrandName';
  @override
  String get welcomeSubtitle => 'Le bon endroit pour maintenant, près de chez vous';
  @override
  String get signIn => 'Connexion';
  @override
  String get createAccount => 'Créer un compte';
  @override
  String get emailAddress => 'E-mail';
  @override
  String get password => 'Mot de passe';
  @override
  String get fullName => 'Nom complet';
  @override
  String get continueWithEmail => 'Continuer par e-mail';
  @override
  String get tellUsYourTravelStyle => 'Comment aimez-vous voyager ?';

  // ── Bookings, payments & experiences ─────────────────────────────────────
  @override
  String get bookHeading => 'Réserver';
  @override
  String get partySizeLabel => 'Nombre de personnes';
  @override
  String get guestsLabel => 'Voyageurs';
  @override
  String get quantityLabel => 'Quantité';
  @override
  String get checkInLabel => 'Arrivée';
  @override
  String get checkOutLabel => 'Départ';
  @override
  String get selectDateLabel => 'Choisir';
  @override
  String get noAvailabilityThisDay => 'Rien de disponible ce jour-là';
  @override
  String get couldNotLoadAvailability => 'Impossible de charger les disponibilités';
  @override
  String get noUpcomingDates => 'Aucune date à venir';
  @override
  String spotsLeft(int n) => 'plus que $n';
  @override
  String get bookFree => 'Réserver gratuitement';
  @override
  String bookAndPay(String amount) => 'Réserver et payer $amount';
  @override
  String bookingTitle(String type) => switch (type) {
        'table' => 'Réserver une table',
        'rental' => 'Louer',
        'stay' => 'Réserver une chambre',
        'session' => 'Réserver un créneau',
        'experience' || 'event' => 'Réserver une place',
        _ => 'Réserver',
      };
  @override
  String get noPaymentNeeded => 'Aucun paiement requis. Venez simplement à l\'heure.';
  @override
  String get dateLabel => 'Date';
  @override
  String get timeLabel => 'Heure';
  @override
  String get todayLabel => 'Aujourd\'hui';
  @override
  String get tomorrowLabel => 'Demain';
  @override
  String get pickTimeHint => 'Choisissez une heure';
  @override
  String get payWithLabel => 'Payer avec';
  @override
  String chargedInCurrency(String currency) => 'Débité en $currency au taux du jour. Votre banque peut ajouter ses propres frais.';
  @override
  String chargedAs(String amount) => 'Vous serez débité de $amount';
  @override
  String get bookingInProgress => 'Réservation…';
  @override
  String get priceFree => 'Gratuit';
  @override
  String pricePerPerson(String amount) => '$amount par personne';
  @override
  String pricePerBooking(String amount) => '$amount par réservation';
  @override
  String pricePerNight(String amount) => '$amount par nuit';
  @override
  String get totalLabel => 'Total';
  @override
  String freeCancellationUntil(int hours) => 'Annulation gratuite jusqu\'à $hours h avant';
  @override
  String lateCancelRefund(int pct) => 'Ensuite, $pct % remboursés';
  @override
  String get lateCancelNoRefund => 'Ensuite, aucun remboursement';
  @override
  String get meetingPointLabel => 'Point de rendez-vous';
  @override
  String get bookedShowAtCheckIn => 'Réservé : à montrer à l\'arrivée';
  @override
  String get reserveToUnlock => 'Réserver pour débloquer';
  @override
  String dealStartsAt(String when) => 'À partir de $when';
  @override
  String get couponShowBeforeBill => 'Montrez ce code avant de demander l\'addition.';
  @override
  String couponUseBy(String when) => 'À utiliser avant $when';
  @override
  String get couponConfirmed => 'Confirmé';
  @override
  String get couponConfirmedNote => 'Votre visite est confirmée. Profitez de l\'offre !';
  @override
  String get loyaltyCardTitle => 'Carte de fidélité';
  @override
  String loyaltyStamps(int stamps, int needed) => '$stamps tampons sur $needed';
  @override
  String loyaltyReward(String reward) => 'Récompense : $reward';
  @override
  String loyaltyRewardReady(String reward) => 'Récompense prête : $reward';
  @override
  String get loyaltyShowCard => 'Montrer la carte';
  @override
  String get loyaltyScanHint => 'Montrez ceci au personnel pour un tampon. Le code change toutes les quelques minutes, une capture d\'écran ne marche pas.';
  @override
  String get loyaltyRewardHint => 'Montrez ceci au personnel quand il vous donne votre récompense.';
  @override
  String get loyaltyStampAdded => 'Tampon ajouté !';
  @override
  String get loyaltyRewardGiven => 'Profitez de votre récompense !';
  @override
  String get loyaltySignIn => 'Connectez-vous pour collecter des tampons.';
  @override
  String dealDailyHours(String hours) => 'Tous les jours $hours';
  @override
  String get dealReserveHint => 'Réservez ci-dessous pour débloquer cette offre. Le code arrive avec votre réservation.';
  @override
  String get bookingDealCode => 'Code de l\'offre : à montrer pour en profiter';
  @override
  String get bookingDealPending => 'Le code de l\'offre arrive dès que la réservation est confirmée.';
  @override
  String get bookingDealUsed => 'Offre utilisée';
  @override
  String get dealReserveUnavailable => 'La réservation pour cette offre n\'est pas ouverte pour l\'instant. Revenez bientôt.';
  @override
  String partyOf(int n) => '$n personnes';
  @override
  String get payTitle => 'Finalisez votre paiement';
  @override
  String payHeldUntil(String time) => 'Votre place est retenue jusqu\'à $time';
  @override
  String get paySecurely => 'Payer en toute sécurité';
  @override
  String payWithSavedCard(String card) => 'Payer avec $card';
  @override
  String get payAnotherWay => 'Payer autrement';
  @override
  String get payWaiting => 'En attente de votre paiement…';
  @override
  String get payExpired => 'Le délai a expiré avant votre paiement. Réservez à nouveau pour choisir un horaire.';
  @override
  String get payNotYet => 'Nous n\'avons pas encore reçu le paiement.';
  @override
  String get payAgain => 'Payer à nouveau';
  @override
  String get payCardNote => 'Vous payez sur la page du prestataire de paiement. $kBrandName ne voit jamais vos données de carte.';
  @override
  String get couldNotOpenPayment => 'Impossible d\'ouvrir la page de paiement';
  @override
  String get upcomingSection => 'À venir';
  @override
  String get pastSection => 'Passées';
  @override
  String get noBookingsYet => 'Aucune réservation';
  @override
  String get noBookingsHint => 'Réservez une table, un cours, une soirée ou une activité depuis la page d\'un lieu.';
  @override
  String get completePayment => 'Finaliser le paiement';
  @override
  String get cancelBookingAction => 'Annuler la réservation';
  @override
  String get cancellingBooking => 'Annulation…';
  @override
  String get cancelBookingTitle => 'Annuler cette réservation ?';
  @override
  String refundFullBack(String amount) => 'Vous serez remboursé de $amount.';
  @override
  String refundPartBack(String refund, String paid) => 'Vous serez remboursé de $refund sur $paid.';
  @override
  String get refundNone => 'Le délai de remboursement est passé : rien ne sera remboursé.';
  @override
  String get keepBooking => 'La garder';
  @override
  String get confirmCancelBooking => 'Oui, annuler';
  @override
  String cancelledWithRefund(String amount) => 'Annulée. $amount vous sera remboursé.';
  @override
  String get bookingCancelled => 'Réservation annulée.';
  @override
  String refundedAmount(String amount) => '$amount remboursés';
  @override
  String paidAmount(String amount) => '$amount payés';
  @override
  String get statusAwaitingPayment => 'Paiement en attente';
  @override
  String get statusConfirmed => 'Confirmée';
  @override
  String get statusCancelled => 'Annulée';
  @override
  String get statusCompleted => 'Terminée';
  @override
  String get statusNoShow => 'Absent';
  @override
  String get statusExpired => 'Expirée';
  @override
  String get experiencesTitle => 'Expériences et événements';
  @override
  String get experiencesSubtitle => 'Cours, soirées et sorties près de chez vous';
  @override
  String get experiencesEmpty => 'Rien à réserver ici pour l\'instant. Revenez bientôt.';
  @override
  String get allCategoriesFilter => 'Tout';
  @override
  String nextDateLabel(String date) => 'Prochaine : $date';
  @override
  String get localHostBadge => 'Hôte local';
  @override
  String get experiencesEntrySubtitle => 'Cours, concerts, balades gourmandes, soirées…';
  @override
  String get payAtCheckoutTitle => 'Vous payez au moment de réserver';
  @override
  String get payAtCheckoutBody => 'Pour une réservation payante, vous payez sur la page sécurisée du prestataire. $kBrandName ne conserve pas vos cartes.';

  // ── Today's plan & vibe circle ─────────────────────────────────────────────
  @override
  String get planQuestionToday => 'Quel est le programme aujourd\'hui ?';
  @override
  String get planQuestionTonight => 'Quel est le programme ce soir ?';
  @override
  String get planQuestionHint => 'Choisissez et nous vous montrerons les lieux proches qui conviennent.';
  @override
  String get planSomethingElse => 'Autre chose';
  @override
  String get planSkipToday => 'Pas aujourd\'hui';
  @override
  String get planClear => 'Effacer le programme du jour';
  @override
  String planChipToday(String plan) => 'Aujourd\'hui : $plan';
  @override
  String planChipTonight(String plan) => 'Ce soir : $plan';
  @override
  String get occDrinksFriends => 'Un verre entre amis';
  @override
  String get occDinnerDate => 'Dîner en amoureux';
  @override
  String get occFamilyDinner => 'Dîner en famille';
  @override
  String get occCoffeeWork => 'Café & travail';
  @override
  String get occLiveMusic => 'Musique live & événements';
  @override
  String get occExplore => 'Explorer & visiter';
  @override
  String get refineLiveMusic => 'Musique live';
  @override
  String get refineCocktails => 'Cocktails';
  @override
  String get refineDeals => 'Offres';
  @override
  String get refineSeaView => 'Vue sur la mer';
  @override
  String get refineRomantic => 'Romantique';
  @override
  String get refineKidFriendly => 'Adapté aux enfants';
  @override
  String get refineLocalFood => 'Cuisine locale';
  @override
  String get refineWorkFriendly => 'Pour travailler';
  @override
  String get refineStrongWifi => 'Bon Wi-Fi';
  @override
  String get refineOpenNow => 'Ouvert maintenant';
  @override
  String get refineHiddenGems => 'Pépites cachées';
  @override
  String vibeMatchCount(int n) => '$n lieux correspondent à votre envie';
  @override
  String get vibeOneMatch => '1 lieu correspond à votre envie';
  @override
  String vibeNoMatches(int km) => 'Aucun lieu ne correspond dans un rayon de $km km';
  @override
  String vibeWithin(int km, String when) => 'Dans un rayon de $km km · $when';
  @override
  String vibeMatchLine(int pct, String km) => '$pct % de correspondance · $km km';
  // Match labels on result cards (spec section 8: 85+, 70–84, 55–69, under 55).
  @override
  String get matchLabelGreat => 'Excellente correspondance';
  @override
  String get matchLabelGood => 'Bonne correspondance';
  @override
  String get matchLabelWorthALook => 'À découvrir';
  @override
  String get matchLabelClosest => 'Option la plus proche';
  @override
  String vibeTryWider(int km) => 'Essayer $km km';
  @override
  String get vibeChangePlan => 'Changer de programme';
  @override
  String get vibeBestDeal => 'Meilleure offre';
  @override
  String get vibeShowAll => 'Afficher tous les lieux';
  @override
  String get vibeOnlyMatches => 'Seulement les correspondances';
  @override
  String get vibeAroundMap => 'autour du centre de la carte';
  @override
  String get vibeTravelAlerts => 'M\'alerter près des lieux qui correspondent quand je sors';
  @override
  String get planReminderTitle => 'Des projets ce soir ?';
  @override
  String get planReminderBody => 'Dites-le-nous et nous trouverons des lieux près de vous.';
  @override
  String get planReminderSetting => 'Rappel du soir';
}
