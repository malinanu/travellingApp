import '../app_strings.dart';
import 'package:spotto/core/brand.g.dart';

class RuStrings implements AppStrings {
  const RuStrings();

  // ── Common ──────────────────────────────────────────────────────────────
  @override
  String get save => 'Сохранить';
  @override
  String get saved => 'Сохранено';
  @override
  String get cancel => 'Отмена';
  @override
  String get next => 'Далее';
  @override
  String get back => 'Назад';
  @override
  String get close => 'Закрыть';
  @override
  String get done => 'Готово';
  @override
  String get continueText => 'Продолжить';
  @override
  String get getStarted => 'Поехали!';
  @override
  String get dismiss => 'Закрыть';
  @override
  String get retry => 'Попробовать снова';
  @override
  String get search => 'Поиск';
  @override
  String get loading => 'Секундочку...';
  @override
  String get error => 'Произошла ошибка';
  @override
  String get somethingWentWrong => 'Что-то пошло не так';
  @override
  String get delete => 'Удалить';
  @override
  String get edit => 'Изменить';
  @override
  String get viewAll => 'Все';

  // ── Language Selection ──────────────────────────────────────────────────
  @override
  String get language => 'Язык';
  @override
  String get chooseLanguageTitle => 'Выберите язык';
  @override
  String get chooseLanguageSubtitle => 'На каком языке вам удобнее пользоваться $kBrandName?';
  @override
  String get changeLanguage => 'Сменить язык';

  // ── Navigation ──────────────────────────────────────────────────────────
  @override
  String get navDiscover => 'Главная';
  @override
  String get navSpots => 'Места';
  @override
  String get navStories => 'Истории';
  @override
  String get navTrip => 'Поездка';

  // ── Discover ────────────────────────────────────────────────────────────
  @override
  String get goodMorning => 'Доброе утро';
  @override
  String get goodAfternoon => 'Добрый день';
  @override
  String get goodEvening => 'Добрый вечер';
  @override
  String get searchPlaceholder => 'Кафе, пляжи, интересные места...';
  @override
  String get recommendedForYou => 'Специально для вас';
  @override
  String get currentVibe => 'Вайб места';
  @override
  String get dailyQuest => 'Квест дня';
  @override
  String get checkIn => 'Чек-ин';
  @override
  String get checkedIn => 'Вы на месте';

  // ── Categories & Spots ──────────────────────────────────────────────────
  @override
  String get categoryCafes => 'Кафе';
  @override
  String get categoryStays => 'Жилье';
  @override
  String get categorySights => 'Интересное';
  @override
  String get categorySurf => 'Серфинг';
  @override
  String get categoryCulture => 'Культура';
  @override
  String get categoryNightlife => 'Вечерняя жизнь';
  @override
  String get openNow => 'Открыто';
  @override
  String get closed => 'Закрыто';
  @override
  String distanceAway(String distance) => '$distance от вас';
  @override
  String get filters => 'Фильтры';
  @override
  String get allRegions => 'Все регионы';

  // ── Stories & Audio ─────────────────────────────────────────────────────
  @override
  String get audioGuides => 'Аудиогиды';
  @override
  String get listen => 'Слушать';
  @override
  String get playing => 'Играет';
  @override
  String get paused => 'Пауза';
  @override
  String get readStory => 'Читать историю';

  // ── Trip ────────────────────────────────────────────────────────────────
  @override
  String get myTrip => 'Моя поездка';
  @override
  String get planATrip => 'Спланировать маршрут';
  @override
  String dayNumber(int number) => 'День $number';
  @override
  String get addStop => 'Добавить остановку';
  @override
  String get directions => 'Маршрут';

  // ── Local Guide ─────────────────────────────────────────────────────────
  @override
  String get localGuide => 'Local Guide';
  @override
  String tunedFor(String style) => 'Под ваш стиль ($style)';
  @override
  String get askYourLocalFriend => 'Спросите у Local Guide...';
  @override
  String get giveMeMoreOptions => 'Покажи еще варианты';
  @override
  String get planATripWithThese => 'Составить маршрут из этих мест';
  @override
  String get clearChat => 'Очистить чат';
  @override
  String get chatCleared => 'История очищена';
  @override
  String get summarize => 'Итог';

  // ── Offers & Deals ──────────────────────────────────────────────────────
  @override
  String get activeOffer => 'Ваша скидка';
  @override
  String get claimOffer => 'Забрать скидку';
  @override
  String get claimed => 'Получено';
  @override
  String get showAtCounter => 'Покажите на кассе';
  @override
  String get hideQrCode => 'Скрыть QR-код';
  @override
  String get tapToShowQr => 'Показать QR-код';
  @override
  String get markAsUsed => 'Использовано';
  @override
  String get offerUsedPerk => 'Скидка использована! Приятного отдыха.';
  @override
  String get markAsUsedTitle => 'Отметить как использованное?';
  @override
  String get markAsUsedConfirm => 'Да, отметить';
  @override
  String get dismissOfferTitle => 'Скрыть предложение?';
  @override
  String get rateAgainIn15Minutes => 'Вы сможете снова оценить это место через 15 минут';

  // ── Profile & Settings ──────────────────────────────────────────────────
  @override
  String get profile => 'Профиль';
  @override
  String get travelStyle => 'Ваш стиль';
  @override
  String get interests => 'Что вам нравится';
  @override
  String get notifications => 'Уведомления';
  @override
  String get account => 'Аккаунт';
  @override
  String get myBookings => 'Мои бронирования';
  @override
  String get myBookingsSubtitle => 'Предстоящие и прошлые поездки';
  @override
  String get passwordAndSecurity => 'Пароль и безопасность';
  @override
  String get passwordAndSecuritySubtitle => 'Смена пароля, 2FA';
  @override
  String get savedPayment => 'Способы оплаты';
  @override
  String get privacy => 'Конфиденциальность';
  @override
  String get privacySubtitle => 'Геолокация и доступ к данным';
  @override
  String get helpAndSupport => 'Помощь и поддержка';
  @override
  String get logOut => 'Выйти';

  // ── Auth & Onboarding ───────────────────────────────────────────────────
  @override
  String get welcomeTitle => 'Добро пожаловать в $kBrandName';
  @override
  String get welcomeSubtitle => 'Нужное место прямо сейчас, рядом с вами';
  @override
  String get signIn => 'Войти';
  @override
  String get createAccount => 'Создать аккаунт';
  @override
  String get emailAddress => 'Электронная почта';
  @override
  String get password => 'Пароль';
  @override
  String get fullName => 'Полное имя';
  @override
  String get continueWithEmail => 'Продолжить через почту';
  @override
  String get tellUsYourTravelStyle => 'Как вы любите путешествовать?';

  // ── Bookings, payments & experiences ─────────────────────────────────────
  @override
  String get bookHeading => 'Бронирование';
  @override
  String get partySizeLabel => 'Количество гостей';
  @override
  String get guestsLabel => 'Гости';
  @override
  String get quantityLabel => 'Количество';
  @override
  String get checkInLabel => 'Заезд';
  @override
  String get checkOutLabel => 'Выезд';
  @override
  String get selectDateLabel => 'Выбрать';
  @override
  String get noAvailabilityThisDay => 'На этот день мест нет';
  @override
  String get couldNotLoadAvailability => 'Не удалось загрузить расписание';
  @override
  String get noUpcomingDates => 'Ближайших дат нет';
  @override
  String spotsLeft(int n) => 'осталось $n';
  @override
  String get bookFree => 'Забронировать бесплатно';
  @override
  String bookAndPay(String amount) => 'Забронировать и оплатить $amount';
  @override
  String bookingTitle(String type) => switch (type) {
        'table' => 'Забронировать столик',
        'rental' => 'Арендовать',
        'stay' => 'Забронировать номер',
        'session' => 'Записаться на время',
        'experience' || 'event' => 'Забронировать место',
        _ => 'Забронировать',
      };
  @override
  String get noPaymentNeeded => 'Оплата не нужна. Просто приходите вовремя.';
  @override
  String get dateLabel => 'Дата';
  @override
  String get timeLabel => 'Время';
  @override
  String get todayLabel => 'Сегодня';
  @override
  String get tomorrowLabel => 'Завтра';
  @override
  String get pickTimeHint => 'Выберите время';
  @override
  String get payWithLabel => 'Способ оплаты';
  @override
  String chargedInCurrency(String currency) => 'Списание в $currency по сегодняшнему курсу. Банк может взять свою комиссию.';
  @override
  String chargedAs(String amount) => 'С вас спишут $amount';
  @override
  String get bookingInProgress => 'Бронируем…';
  @override
  String get priceFree => 'Бесплатно';
  @override
  String pricePerPerson(String amount) => '$amount с человека';
  @override
  String pricePerBooking(String amount) => '$amount за бронирование';
  @override
  String pricePerNight(String amount) => '$amount за ночь';
  @override
  String get totalLabel => 'Итого';
  @override
  String freeCancellationUntil(int hours) => 'Бесплатная отмена за $hours ч до начала';
  @override
  String lateCancelRefund(int pct) => 'Позже вернём $pct%';
  @override
  String get lateCancelNoRefund => 'Позже деньги не возвращаются';
  @override
  String get meetingPointLabel => 'Место встречи';
  @override
  String get bookedShowAtCheckIn => 'Забронировано: покажите при входе';
  @override
  String get reserveToUnlock => 'Забронируйте, чтобы открыть';
  @override
  String dealStartsAt(String when) => 'С $when';
  @override
  String get couponShowBeforeBill => 'Покажите этот код до того, как попросите счёт.';
  @override
  String couponUseBy(String when) => 'Действует до $when';
  @override
  String get couponConfirmed => 'Подтверждено';
  @override
  String get couponConfirmedNote => 'Ваш визит подтверждён. Приятного пользования!';
  @override
  String get loyaltyCardTitle => 'Карта лояльности';
  @override
  String loyaltyStamps(int stamps, int needed) => '$stamps из $needed штампов';
  @override
  String loyaltyReward(String reward) => 'Награда: $reward';
  @override
  String loyaltyRewardReady(String reward) => 'Награда готова: $reward';
  @override
  String get loyaltyShowCard => 'Показать карту';
  @override
  String get loyaltyScanHint => 'Покажите это персоналу, чтобы получить штамп. Код меняется каждые несколько минут, скриншот не сработает.';
  @override
  String get loyaltyRewardHint => 'Покажите это персоналу, когда вам выдают награду.';
  @override
  String get loyaltyStampAdded => 'Штамп добавлен!';
  @override
  String get loyaltyRewardGiven => 'Наслаждайтесь наградой!';
  @override
  String get loyaltySignIn => 'Войдите, чтобы собирать штампы.';
  @override
  String dealDailyHours(String hours) => 'Ежедневно $hours';
  @override
  String get dealReserveHint => 'Забронируйте ниже, чтобы открыть это предложение. Код придёт вместе с бронью.';
  @override
  String get bookingDealCode => 'Код предложения: покажите, чтобы воспользоваться';
  @override
  String get bookingDealPending => 'Код предложения появится после подтверждения брони.';
  @override
  String get bookingDealUsed => 'Предложение использовано';
  @override
  String get dealReserveUnavailable => 'Бронирование для этого предложения сейчас закрыто. Загляните позже.';
  @override
  String partyOf(int n) => 'Гостей: $n';
  @override
  String get payTitle => 'Завершите оплату';
  @override
  String payHeldUntil(String time) => 'Место за вами до $time';
  @override
  String get paySecurely => 'Оплатить безопасно';
  @override
  String payWithSavedCard(String card) => 'Оплатить картой $card';
  @override
  String get payAnotherWay => 'Оплатить другим способом';
  @override
  String get payWaiting => 'Ждём подтверждения оплаты…';
  @override
  String get payExpired => 'Время брони истекло до оплаты. Забронируйте заново.';
  @override
  String get payNotYet => 'Оплата ещё не поступила.';
  @override
  String get payAgain => 'Оплатить снова';
  @override
  String get payCardNote => 'Оплата проходит на странице платёжного сервиса. $kBrandName не видит данные вашей карты.';
  @override
  String get couldNotOpenPayment => 'Не удалось открыть страницу оплаты';
  @override
  String get upcomingSection => 'Предстоящие';
  @override
  String get pastSection => 'Прошедшие';
  @override
  String get noBookingsYet => 'Пока нет бронирований';
  @override
  String get noBookingsHint => 'Бронируйте столик, мастер-класс, вечер или впечатление на странице места.';
  @override
  String get completePayment => 'Завершить оплату';
  @override
  String get cancelBookingAction => 'Отменить бронь';
  @override
  String get cancellingBooking => 'Отменяем…';
  @override
  String get cancelBookingTitle => 'Отменить это бронирование?';
  @override
  String refundFullBack(String amount) => 'Мы вернём $amount.';
  @override
  String refundPartBack(String refund, String paid) => 'Мы вернём $refund из $paid.';
  @override
  String get refundNone => 'Срок возврата прошёл, деньги не вернутся.';
  @override
  String get keepBooking => 'Оставить';
  @override
  String get confirmCancelBooking => 'Да, отменить';
  @override
  String cancelledWithRefund(String amount) => 'Отменено. $amount вернётся вам.';
  @override
  String get bookingCancelled => 'Бронирование отменено.';
  @override
  String refundedAmount(String amount) => 'Возвращено $amount';
  @override
  String paidAmount(String amount) => 'Оплачено $amount';
  @override
  String get statusAwaitingPayment => 'Ожидает оплаты';
  @override
  String get statusConfirmed => 'Подтверждено';
  @override
  String get statusCancelled => 'Отменено';
  @override
  String get statusCompleted => 'Завершено';
  @override
  String get statusNoShow => 'Неявка';
  @override
  String get statusExpired => 'Истекло';
  @override
  String get experiencesTitle => 'Впечатления и события';
  @override
  String get experiencesSubtitle => 'Мастер-классы, вечеринки и развлечения рядом с вами';
  @override
  String get experiencesEmpty => 'Здесь пока нечего бронировать. Загляните позже.';
  @override
  String get allCategoriesFilter => 'Все';
  @override
  String nextDateLabel(String date) => 'Ближайшая: $date';
  @override
  String get localHostBadge => 'Местный гид';
  @override
  String get experiencesEntrySubtitle => 'Мастер-классы, живая музыка, гастропрогулки, вечеринки…';
  @override
  String get payAtCheckoutTitle => 'Оплата при бронировании';
  @override
  String get payAtCheckoutBody => 'Платные бронирования оплачиваются на защищённой странице платёжного сервиса. $kBrandName не хранит карты.';

  // ── Today's plan & vibe circle ─────────────────────────────────────────────
  @override
  String get planQuestionToday => 'Какие планы на сегодня?';
  @override
  String get planQuestionTonight => 'Какие планы на вечер?';
  @override
  String get planQuestionHint => 'Выберите вариант, и мы покажем подходящие места рядом.';
  @override
  String get planSomethingElse => 'Что-то другое';
  @override
  String get planSkipToday => 'Не сегодня';
  @override
  String get planClear => 'Сбросить план на сегодня';
  @override
  String planChipToday(String plan) => 'Сегодня: $plan';
  @override
  String planChipTonight(String plan) => 'Вечером: $plan';
  @override
  String get occDrinksFriends => 'Выпить с друзьями';
  @override
  String get occDinnerDate => 'Ужин вдвоём';
  @override
  String get occFamilyDinner => 'Семейный ужин';
  @override
  String get occCoffeeWork => 'Кофе и работа';
  @override
  String get occLiveMusic => 'Живая музыка и события';
  @override
  String get occExplore => 'Прогулки и достопримечательности';
  @override
  String get refineLiveMusic => 'Живая музыка';
  @override
  String get refineCocktails => 'Коктейли';
  @override
  String get refineDeals => 'Скидки';
  @override
  String get refineSeaView => 'Вид на море';
  @override
  String get refineRomantic => 'Романтично';
  @override
  String get refineKidFriendly => 'Для детей';
  @override
  String get refineLocalFood => 'Местная кухня';
  @override
  String get refineWorkFriendly => 'Для работы';
  @override
  String get refineStrongWifi => 'Быстрый Wi-Fi';
  @override
  String get refineOpenNow => 'Открыто сейчас';
  @override
  String get refineHiddenGems => 'Скрытые жемчужины';
  @override
  String vibeMatchCount(int n) => 'Подходящих мест: $n';
  @override
  String get vibeOneMatch => 'Подходящих мест: 1';
  @override
  String vibeNoMatches(int km) => 'В радиусе $km км ничего не нашлось';
  @override
  String vibeWithin(int km, String when) => 'В радиусе $km км · $when';
  @override
  String vibeMatchLine(int pct, String km) => 'Совпадение $pct% · $km км';
  // Match labels on result cards (spec section 8: 85+, 70–84, 55–69, under 55).
  @override
  String get matchLabelGreat => 'Отличное совпадение';
  @override
  String get matchLabelGood => 'Хорошее совпадение';
  @override
  String get matchLabelWorthALook => 'Стоит взглянуть';
  @override
  String get matchLabelClosest => 'Ближайший вариант';
  @override
  String vibeTryWider(int km) => 'Попробовать $km км';
  @override
  String get vibeChangePlan => 'Изменить план';
  @override
  String get vibeBestDeal => 'Лучшее предложение';
  @override
  String get vibeShowAll => 'Показать все места';
  @override
  String get vibeOnlyMatches => 'Только подходящие';
  @override
  String get vibeAroundMap => 'вокруг центра карты';
  @override
  String get vibeTravelAlerts => 'Сообщать о подходящих местах, когда я вне дома';
  @override
  String get planReminderTitle => 'Планы на вечер?';
  @override
  String get planReminderBody => 'Расскажите, и мы найдём места рядом.';
  @override
  String get planReminderSetting => 'Вечернее напоминание';
}
