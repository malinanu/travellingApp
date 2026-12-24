package httpapi

// Made-up data the template manager previews and test-sends each email
// with. None of it is real: no live link, code or person.

import (
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	sampleBusiness   = "Lagoon Cafe"
	sampleService    = "Sunset kayak tour"
	samplePortalURL  = "https://vendor.example.com"
	sampleAdminURL   = "https://admin.example.com"
	sampleLink       = "https://example.com/sample-link"
	sampleCode       = "SPT-4821"
	samplePin        = "000000"
	sampleNewEmail   = "new.address@example.com"
	sampleRole       = "manager"
	sampleOfferTitle = "Free extra shot with any coffee"
	sampleAmount     = "LKR 4,500.00"
)

// sampleTime is a fixed moment so previews don't change between loads.
var sampleTime = time.Date(2027, 1, 15, 4, 30, 0, 0, time.UTC) // 10:00 in Sri Lanka

func sampleBooking() domain.Booking {
	return domain.Booking{
		ID: "sample-booking", Code: sampleCode, ServiceName: sampleService, StartAt: sampleTime,
		PartySize: 2, AmountMinor: 450000, PaymentStatus: domain.PaymentPaid,
	}
}

func sampleVendor() domain.Vendor {
	return domain.Vendor{ID: "sample-vendor", Name: sampleBusiness, Category: "Cafe", Town: "Negombo"}
}

func sampleRefund() postgres.Refund {
	return postgres.Refund{ID: "sample-refund", AmountMinor: 450000, Currency: "LKR", Status: "succeeded", BookingCode: sampleCode}
}

func samplePurchase() postgres.Purchase {
	paid := sampleTime
	return postgres.Purchase{ID: "sample-receipt", Description: "Galle Fort walking guide", AmountMinor: 150000, Currency: "LKR", CreatedAt: sampleTime, PaidAt: &paid}
}

func samplePayout() postgres.Payout {
	return postgres.Payout{ID: "sample-payout", AmountMinor: 450000, Currency: "LKR", PeriodEnd: sampleTime, BankReference: "REF-0001", AccountLast4: "1234"}
}

func sampleWeeklyReport() weeklyReport {
	return weeklyReport{
		WeekStart:  sampleTime.AddDate(0, 0, -7),
		Cur:        domain.VendorDay{Impressions: 420, ProfileViews: 64, Directions: 18, Calls: 5, Claims: 9, Redemptions: 6, Bookings: 3},
		Prev:       domain.VendorDay{Impressions: 380, ProfileViews: 50, Directions: 15, Calls: 4, Claims: 7, Redemptions: 5, Bookings: 2},
		TopOffer:   sampleOfferTitle,
		TopOfferN:  6,
		LiveOffers: 1,
	}
}

func sampleBillingEvent() postgres.BillingPaymentEvent {
	return postgres.BillingPaymentEvent{
		Order:       domain.PaymentOrder{PackageSlug: "growth", Interval: domain.IntervalMonthly},
		AmountCents: 450000, Currency: "LKR",
	}
}
