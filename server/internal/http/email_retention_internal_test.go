package httpapi

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// The three emails are in the catalogue, the template list, the timing
// list and (the statement) behind the Payout emails switch.
func TestRetentionEmailsRegistered(t *testing.T) {
	for _, k := range []string{emailTravellerWinback, emailVendorGrowthTips, emailVendorMonthlyStatement} {
		if _, ok := emailCatalogByKey[k]; !ok {
			t.Errorf("%s missing from the catalogue map", k)
		}
		n := 0
		for _, c := range emailCatalog {
			if c.Key == k {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s is %d times in the catalogue list", k, n)
		}
	}
	if emailCategory(emailTravellerWinback) != postgres.EmailMarketing || emailCategory(emailVendorGrowthTips) != postgres.EmailMarketing {
		t.Error("we miss you and growth tips are marketing")
	}
	if emailCategory(emailVendorMonthlyStatement) != postgres.EmailNotification {
		t.Error("the statement is a notification")
	}
	for _, k := range []string{emailTravellerWinback, emailVendorMonthlyStatement} {
		if emailTemplateByKey[k] == nil {
			t.Errorf("%s has no template", k)
		}
	}
	if got := emailTopicFor(emailVendorMonthlyStatement, postgres.EmailNotification); got != topicPayouts {
		t.Errorf("statement topic = %q, want payouts", got)
	}
	if got := emailTopicFor(emailVendorGrowthTips, postgres.EmailMarketing); got != topicGrowthTips {
		t.Errorf("growth tips topic = %q", got)
	}
	if got := emailTopicFor(emailTravellerWinback, postgres.EmailMarketing); got != topicMarketing {
		t.Errorf("we miss you topic = %q", got)
	}
	st := newEmailAutomationState(nil)
	if st.timing(emailTravellerWinback, timingInactiveDays) != 30 || st.timing(emailTravellerWinback, timingDailyLimit) != 500 ||
		st.timing(emailVendorMonthlyStatement, timingSendDay) != 1 || st.timing(emailVendorMonthlyStatement, timingLinkDays) != 90 {
		t.Error("timing defaults")
	}
	// An admin's saved value is used, an out-of-range one ignored.
	st = newEmailAutomationState([]postgres.EmailAutomationSetting{{Key: emailTravellerWinback, Enabled: true,
		Timings: map[string]int{timingInactiveDays: 45, timingDailyLimit: 0}}})
	if st.timing(emailTravellerWinback, timingInactiveDays) != 45 || st.timing(emailTravellerWinback, timingDailyLimit) != 500 {
		t.Error("saved timings")
	}
}

func TestStatementDue(t *testing.T) {
	col := domain.ColomboTZ
	cases := []struct {
		now       time.Time
		day, hour int
		month     string
		due       bool
	}{
		{time.Date(2026, 12, 1, 8, 59, 0, 0, col), 1, 9, "2026-11", false},
		{time.Date(2026, 12, 1, 9, 0, 0, 0, col), 1, 9, "2026-11", true},
		{time.Date(2026, 12, 20, 3, 0, 0, 0, col), 1, 9, "2026-11", true},
		{time.Date(2027, 1, 2, 10, 0, 0, 0, col), 3, 9, "2026-12", false},
		{time.Date(2027, 1, 3, 9, 30, 0, 0, col), 3, 9, "2026-12", true},
		// 20:00 UTC on Nov 30 is already Dec 1 in Colombo.
		{time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC), 1, 0, "2026-11", true},
	}
	for _, c := range cases {
		m, due := statementDue(c.now, c.day, c.hour)
		if m.Format("2006-01") != c.month || due != c.due || m.Day() != 1 || m.Hour() != 0 {
			t.Errorf("%v day %d hour %d: got %v %v", c.now, c.day, c.hour, m, due)
		}
	}
}

func TestVendorStatementLink(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, sriLankaLocation)
	exp := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	q := url.Values{"v": {"ven_1"}, "m": {"2026-11"}, "e": {strconv.FormatInt(exp.Unix(), 10)}}
	q.Set("s", vendorStatementSig(key, "ven_1", "2026-11", exp.Unix()))

	v, m, expired, ok := verifyVendorStatementLink(key, q, exp.Add(-time.Hour))
	if !ok || expired || v != "ven_1" || !m.Equal(month) {
		t.Fatalf("good link: %v %v %v %v", v, m, expired, ok)
	}
	if _, _, expired, ok := verifyVendorStatementLink(key, q, exp.Add(time.Hour)); !ok || !expired {
		t.Error("a link past its expiry should read as expired")
	}
	for name, change := range map[string]func(url.Values){
		"other vendor": func(q url.Values) { q.Set("v", "ven_2") },
		"other month":  func(q url.Values) { q.Set("m", "2026-10") },
		"longer life":  func(q url.Values) { q.Set("e", strconv.FormatInt(exp.Unix()+86400, 10)) },
		"no signature": func(q url.Values) { q.Del("s") },
	} {
		bad := url.Values{}
		for k, vs := range q {
			bad[k] = append([]string(nil), vs...)
		}
		change(bad)
		if _, _, _, ok := verifyVendorStatementLink(key, bad, exp.Add(-time.Hour)); ok {
			t.Errorf("%s: a changed link must not verify", name)
		}
	}
	if _, _, _, ok := verifyVendorStatementLink([]byte("another key, another key, another"), q, exp.Add(-time.Hour)); ok {
		t.Error("a link signed with another key must not verify")
	}
	if _, _, _, ok := verifyVendorStatementLink(nil, q, exp.Add(-time.Hour)); ok {
		t.Error("no key, no links")
	}
}

// The PDF is well formed: every xref offset points at its object, and the
// figures are on the page.
func TestStatementPDF(t *testing.T) {
	st := sampleStatement()
	for i := 0; i < 40; i++ { // enough payouts to need a second page
		st.Payouts = append(st.Payouts, postgres.StatementPayout{ID: fmt.Sprint(i), PaidAt: st.From.AddDate(0, 0, 3), AmountMinor: 100000, BankReference: "REF-(" + strconv.Itoa(i) + ")"})
	}
	v := domain.Vendor{ID: "ven_pdf", Name: "Lagoon Café (Negombo) — ලංකා"}
	pdf := statementPDF(v, st, st.To.AddDate(0, 0, 2))
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(pdf[xref:], []byte("xref\n")) {
		t.Fatal("startxref doesn't point at the xref table")
	}
	lines := strings.Split(string(pdf[xref:]), "\n")
	var count int
	fmt.Sscanf(lines[1], "0 %d", &count)
	for i := 1; i < count; i++ {
		off, _ := strconv.Atoi(strings.Fields(lines[2+i])[0])
		if want := fmt.Sprintf("%d 0 obj", i); !bytes.HasPrefix(pdf[off:], []byte(want)) {
			t.Fatalf("object %d not at its offset", i)
		}
	}
	text := string(pdf)
	for _, want := range []string{
		"Lagoon Caf? \\(Negombo\\) - ????", // non-Latin script and accents as ?, brackets escaped
		"December 2026", "LKR 81,000", "LKR 26,850", "REF-\\(39\\)", "Page 3 of 3", "/Count 3",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("PDF should contain %q", want)
		}
	}
	if strings.Contains(text, "month so far") {
		t.Error("a finished month isn't marked as partial")
	}
	if partial := string(statementPDF(v, st, st.From.AddDate(0, 0, 5))); !strings.Contains(partial, "month so far") {
		t.Error("the current month should say it isn't over")
	}
}

func TestStatementLines(t *testing.T) {
	st := sampleStatement()
	_, money := statementLines(st)
	got := map[string]string{}
	for _, d := range money {
		got[d.Label] = d.Value
	}
	if got["Spotto commission"] != "-LKR 8,100" || got["Per-guest fees"] != "-LKR 600" || got["Owed to you at month end"] != "LKR 26,850" {
		t.Errorf("money lines: %v", got)
	}
	if _, ok := got["Adjustments"]; ok {
		t.Error("a zero line is left out")
	}
	st.BalanceMinor = -5000
	_, money = statementLines(st)
	if last := money[len(money)-1]; last.Label != "You owed Spotto at month end" || last.Value != "LKR 50" {
		t.Errorf("negative balance: %v", last)
	}
}

func TestGrowthTipsValidate(t *testing.T) {
	ok := growthTipsInput{Subject: " Three quick wins ", Body: "Tip one.\r\n\r\nTip two.", ButtonLabel: "Open offers", ButtonURL: "https://vendor.example.com/offers"}
	if msg := ok.validate(); msg != "" || ok.Subject != "Three quick wins" || ok.Body != "Tip one.\n\nTip two." {
		t.Fatalf("valid input: %q %+v", msg, ok)
	}
	for name, in := range map[string]growthTipsInput{
		"no subject":    {Body: "x"},
		"two lines":     {Subject: "a\nb", Body: "x"},
		"long subject":  {Subject: strings.Repeat("a", 151), Body: "x"},
		"no body":       {Subject: "a"},
		"long body":     {Subject: "a", Body: strings.Repeat("b", 5001)},
		"label only":    {Subject: "a", Body: "b", ButtonLabel: "Go"},
		"http link":     {Subject: "a", Body: "b", ButtonLabel: "Go", ButtonURL: "http://example.com"},
		"script link":   {Subject: "a", Body: "b", ButtonLabel: "Go", ButtonURL: "javascript:alert(1)"},
		"relative link": {Subject: "a", Body: "b", ButtonLabel: "Go", ButtonURL: "/offers"},
		"long label":    {Subject: "a", Body: "b", ButtonLabel: strings.Repeat("g", 41), ButtonURL: "https://example.com"},
	} {
		if msg := in.validate(); msg == "" {
			t.Errorf("%s: should be refused", name)
		}
	}
	e := growthTipsMail(postgres.TipBroadcast{Subject: "S", Body: "One <b>bold</b>.\n\nTwo."}, "Lagoon Cafe")
	html := renderEmail(e)
	if !strings.Contains(html, "One &lt;b&gt;bold&lt;/b&gt;.") || strings.Contains(html, "<b>bold") || !strings.Contains(html, "Lagoon Cafe") {
		t.Error("the admin's text is escaped and the business named in the footer")
	}
}

func TestFirstNameOr(t *testing.T) {
	if firstNameOr("  Amaya Perera ", "there") != "Amaya" || firstNameOr(" ", "there") != "there" {
		t.Error("firstNameOr")
	}
}
