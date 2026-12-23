package holidays

import "time"

// PoyaDays are Sri Lanka's full moon Poya days, as dates in Sri Lanka time
// ("2006-01-02"). Matching uses them (Matching & Onboarding Spec, section
// 7 step 1 and step 5): on a Poya day bars don't serve alcohol, so drinks,
// after-work drinks and party are not predicted, and every Poya day is a
// public holiday (day_type weekend).
//
// Sources:
//   - 2026: the Government of Sri Lanka calendar for 2026,
//     https://documents.gov.lk/view/calander/2026/2026_E.pdf (13 Poya
//     days, Adhi Poson on 30 May included).
//   - 2027: the 2027 public holiday table at
//     https://www.officeholidays.com/countries/sri-lanka/2027, which follows
//     the gazette. Check it against the official 2027 calendar when it is
//     published.
//
// The list needs a yearly update: add the next year's dates from the
// government calendar before 1 December.
var PoyaDays = map[string]string{
	"2026-01-03": "Duruthu Full Moon Poya",
	"2026-02-01": "Navam Full Moon Poya",
	"2026-03-02": "Medin Full Moon Poya",
	"2026-04-01": "Bak Full Moon Poya",
	"2026-05-01": "Vesak Full Moon Poya",
	"2026-05-30": "Adhi Poson Full Moon Poya",
	"2026-06-29": "Poson Full Moon Poya",
	"2026-07-29": "Esala Full Moon Poya",
	"2026-08-27": "Nikini Full Moon Poya",
	"2026-09-26": "Binara Full Moon Poya",
	"2026-10-25": "Vap Full Moon Poya",
	"2026-11-24": "Il Full Moon Poya",
	"2026-12-23": "Unduvap Full Moon Poya",

	"2027-01-22": "Duruthu Full Moon Poya",
	"2027-02-20": "Navam Full Moon Poya",
	"2027-03-22": "Medin Full Moon Poya",
	"2027-04-20": "Bak Full Moon Poya",
	"2027-05-19": "Vesak Full Moon Poya",
	"2027-06-18": "Poson Full Moon Poya",
	"2027-07-18": "Esala Full Moon Poya",
	"2027-08-16": "Nikini Full Moon Poya",
	"2027-09-15": "Binara Full Moon Poya",
	"2027-10-15": "Vap Full Moon Poya",
	"2027-11-13": "Il Full Moon Poya",
	"2027-12-13": "Unduvap Full Moon Poya",
}

var colombo = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		return time.FixedZone("Asia/Colombo", 5*3600+1800)
	}
	return loc
}()

// IsPoyaDay reports whether t falls on a Poya day in Sri Lanka time.
func IsPoyaDay(t time.Time) bool {
	_, ok := PoyaDays[t.In(colombo).Format("2006-01-02")]
	return ok
}

// IsSriLankaPublicHoliday reports whether t falls on a Sri Lankan public
// holiday in Sri Lanka time: a Poya day or a date in
// StaticSriLankaHolidays. Lunar holidays other than Poya (Eid, Deepavali)
// are not in either list yet.
func IsSriLankaPublicHoliday(t time.Time) bool {
	if IsPoyaDay(t) {
		return true
	}
	day := t.In(colombo).Format("2006-01-02")
	for _, h := range StaticSriLankaHolidays {
		if h.Date.Format("2006-01-02") == day {
			return true
		}
	}
	return false
}
