// Traveller push switches (GET/PUT /me/push-settings). The API's defaults
// are everything on. The "news" key is shown as "Offers & promotions".

/// Keys the API uses, in the order the Privacy page lists them.
const pushSettingKeys = ['bookings', 'flashSales', 'inspirationReady', 'news'];

/// Default for a switch the response doesn't carry.
bool pushSettingDefault(String key) => true;

/// Reads the API's settings JSON into a full set of switches. Returns null
/// when the response isn't the expected map (an older server, say), so the
/// page can leave the switches out rather than show wrong values.
Map<String, bool>? parsePushSettings(Object? data) {
  if (data is! Map) return null;
  return {
    for (final k in pushSettingKeys)
      k: data[k] is bool ? data[k] as bool : pushSettingDefault(k),
  };
}
