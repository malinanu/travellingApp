/// Base contract for all translated strings across Spotto.
/// Adding a new language simply requires implementing this interface.
abstract class AppStrings {
  // ── Common ──────────────────────────────────────────────────────────────
  String get save;
  String get saved;
  String get cancel;
  String get next;
  String get back;
  String get close;
  String get done;
  String get continueText;
  String get getStarted;
  String get dismiss;
  String get retry;
  String get search;
  String get loading;
  String get error;
  String get somethingWentWrong;
  String get delete;
  String get edit;
  String get viewAll;

  // ── Language Selection ──────────────────────────────────────────────────
  String get language;
  String get chooseLanguageTitle;
  String get chooseLanguageSubtitle;
  String get changeLanguage;

  // ── Navigation ──────────────────────────────────────────────────────────
  String get navDiscover;
  String get navSpots;
  String get navStories;
  String get navTrip;

  // ── Discover ────────────────────────────────────────────────────────────
  String get goodMorning;
  String get goodAfternoon;
  String get goodEvening;
  String get searchPlaceholder;
  String get recommendedForYou;
  String get currentVibe;
  String get dailyQuest;
  String get checkIn;
  String get checkedIn;

  // ── Categories & Spots ──────────────────────────────────────────────────
  String get categoryCafes;
  String get categoryStays;
  String get categorySights;
  String get categorySurf;
  String get categoryCulture;
  String get categoryNightlife;
  String get openNow;
  String get closed;
  String distanceAway(String distance);
  String get filters;
  String get allRegions;

  // ── Stories & Audio ─────────────────────────────────────────────────────
  String get audioGuides;
  String get listen;
  String get playing;
  String get paused;
  String get readStory;

  // ── Trip ────────────────────────────────────────────────────────────────
  String get myTrip;
  String get planATrip;
  String dayNumber(int number);
  String get addStop;
  String get directions;

  // ── Local Guide ─────────────────────────────────────────────────────────
  String get localGuide;
  String tunedFor(String style);
  String get askYourLocalFriend;
  String get giveMeMoreOptions;
  String get planATripWithThese;
  String get clearChat;
  String get chatCleared;
  String get summarize;

  // ── Offers & Deals ──────────────────────────────────────────────────────
  String get activeOffer;
  String get claimOffer;
  String get claimed;
  String get showAtCounter;
  String get hideQrCode;
  String get tapToShowQr;
  String get markAsUsed;
  String get offerUsedPerk;
  String get markAsUsedTitle;
  String get markAsUsedConfirm;
  String get dismissOfferTitle;
  String get rateAgainIn15Minutes;

  // ── Profile & Settings ──────────────────────────────────────────────────
  String get profile;
  String get travelStyle;
  String get interests;
  String get notifications;
  String get account;
  String get myBookings;
  String get myBookingsSubtitle;
  String get passwordAndSecurity;
  String get passwordAndSecuritySubtitle;
  String get savedPayment;
  String get privacy;
  String get privacySubtitle;
  String get helpAndSupport;
  String get logOut;

  // ── Auth & Onboarding ───────────────────────────────────────────────────
  String get welcomeTitle;
  String get welcomeSubtitle;
  String get signIn;
  String get createAccount;
  String get emailAddress;
  String get password;
  String get fullName;
  String get continueWithEmail;
  String get tellUsYourTravelStyle;

  // ── Bookings, payments & experiences ─────────────────────────────────────
  String get bookHeading;
  String get partySizeLabel;
  /// Heading of the booking card for a service type ("Reserve a table").
  String bookingTitle(String type);
  String get noPaymentNeeded;
  String get dateLabel;
  String get timeLabel;
  String get todayLabel;
  String get tomorrowLabel;
  String get pickTimeHint;
  String get guestsLabel;
  String get quantityLabel;
  String get checkInLabel;
  String get checkOutLabel;
  String get selectDateLabel;
  String get noAvailabilityThisDay;
  String get couldNotLoadAvailability;
  String get noUpcomingDates;
  String spotsLeft(int n);
  String get bookFree;
  String bookAndPay(String amount);
  String get payWithLabel;
  String chargedInCurrency(String currency);
  String chargedAs(String amount);
  String get bookingInProgress;
  String get priceFree;
  String pricePerPerson(String amount);
  String pricePerBooking(String amount);
  String pricePerNight(String amount);
  String get totalLabel;
  String freeCancellationUntil(int hours);
  String lateCancelRefund(int pct);
  String get lateCancelNoRefund;
  String get meetingPointLabel;
  String get bookedShowAtCheckIn;
  String get reserveToUnlock;
  String dealStartsAt(String when);
  /// On a claimed coupon: show it before the bill, so the discount goes on it.
  String get couponShowBeforeBill;
  /// On a claimed coupon: when it stops working ("Use by 5:00 PM").
  String couponUseBy(String when);
  /// The coupon card once staff have scanned it.
  String get couponConfirmed;
  String get couponConfirmedNote;
  /// The loyalty card on a place (Deals 8/8): stamps collected with a
  /// personal QR that staff scan.
  String get loyaltyCardTitle;
  String loyaltyStamps(int stamps, int needed);
  String loyaltyReward(String reward);
  String loyaltyRewardReady(String reward);
  String get loyaltyShowCard;
  String get loyaltyScanHint;
  String get loyaltyRewardHint;
  String get loyaltyStampAdded;
  String get loyaltyRewardGiven;
  String get loyaltySignIn;
  /// A deal's daily hours ("Daily 2:00 PM - 5:00 PM").
  String dealDailyHours(String hours);
  String get dealReserveHint;
  String get bookingDealCode;
  String get bookingDealPending;
  String get bookingDealUsed;
  String get dealReserveUnavailable;
  String partyOf(int n);
  String get payTitle;
  String payHeldUntil(String time);
  String get paySecurely;
  /// Pays with a saved card, e.g. "Pay with Visa •••• 4242".
  String payWithSavedCard(String card);
  String get payAnotherWay;
  String get payWaiting;
  String get payExpired;
  String get payNotYet;
  String get payAgain;
  String get payCardNote;
  String get couldNotOpenPayment;
  String get upcomingSection;
  String get pastSection;
  String get noBookingsYet;
  String get noBookingsHint;
  String get completePayment;
  String get cancelBookingAction;
  String get cancellingBooking;
  String get cancelBookingTitle;
  String refundFullBack(String amount);
  String refundPartBack(String refund, String paid);
  String get refundNone;
  String get keepBooking;
  String get confirmCancelBooking;
  String cancelledWithRefund(String amount);
  String get bookingCancelled;
  String refundedAmount(String amount);
  String paidAmount(String amount);
  String get statusAwaitingPayment;
  String get statusConfirmed;
  String get statusCancelled;
  String get statusCompleted;
  String get statusNoShow;
  String get statusExpired;
  String get experiencesTitle;
  String get experiencesSubtitle;
  String get experiencesEmpty;
  String get allCategoriesFilter;
  String nextDateLabel(String date);
  String get localHostBadge;
  String get experiencesEntrySubtitle;
  String get payAtCheckoutTitle;
  String get payAtCheckoutBody;

  // ── Today's plan & vibe circle ─────────────────────────────────────────────
  String get planQuestionToday;
  String get planQuestionTonight;
  String get planQuestionHint;
  String get planSomethingElse;
  String get planSkipToday;
  String get planClear;
  String planChipToday(String plan);
  String planChipTonight(String plan);
  String get occDrinksFriends;
  String get occDinnerDate;
  String get occFamilyDinner;
  String get occCoffeeWork;
  String get occLiveMusic;
  String get occExplore;
  String get refineLiveMusic;
  String get refineCocktails;
  String get refineDeals;
  String get refineSeaView;
  String get refineRomantic;
  String get refineKidFriendly;
  String get refineLocalFood;
  String get refineWorkFriendly;
  String get refineStrongWifi;
  String get refineOpenNow;
  String get refineHiddenGems;
  String vibeMatchCount(int n);
  String get vibeOneMatch;
  String vibeNoMatches(int km);
  String vibeWithin(int km, String when);
  String vibeMatchLine(int pct, String km);
  // Match labels on result cards (spec section 8: 85+, 70–84, 55–69, under 55).
  String get matchLabelGreat;
  String get matchLabelGood;
  String get matchLabelWorthALook;
  String get matchLabelClosest;
  String vibeTryWider(int km);
  String get vibeChangePlan;
  String get vibeBestDeal;
  String get vibeShowAll;
  String get vibeOnlyMatches;
  String get vibeAroundMap;
  String get vibeTravelAlerts;
  String get planReminderTitle;
  String get planReminderBody;
  String get planReminderSetting;
}
