package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func TestBroadcastInputNormalize(t *testing.T) {
	ok := broadcastInput{Subject: "  Hello\nthere ", Body: "One\n\n\nTwo", Audience: domain.AudienceSegment{
		Kind: domain.AudienceTravellers, Interests: []string{" food ", "food", ""}, Plans: []string{"pro"}}}
	if msg := ok.normalize(); msg != "" {
		t.Fatalf("valid draft refused: %s", msg)
	}
	if ok.Subject != "Hello there" || len(ok.Audience.Interests) != 1 || ok.Audience.Plans != nil {
		t.Errorf("not cleaned: %+v", ok)
	}
	if p := broadcastParagraphs(ok.Body); len(p) != 2 || p[1] != "Two" {
		t.Errorf("paragraphs: %q", p)
	}
	news := broadcastInput{Subject: "s", Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceNewsletter, Countries: []string{"LK"}}}
	if msg := news.normalize(); msg != "" || news.Audience.Countries != nil {
		t.Errorf("newsletter takes no filters: %q %+v", msg, news.Audience)
	}
	bad := []broadcastInput{
		{Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers}},
		{Subject: "s", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers}},
		{Subject: "s", Body: "b", Audience: domain.AudienceSegment{Kind: "admins"}},
		{Subject: "s", Body: "b", ButtonLabel: "Go", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers}},
		{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonURL: "http://x.test", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers}},
		{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonURL: "javascript:alert(1)", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers}},
		{Subject: "s", Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceVendors, Statuses: []string{"deleted"}}},
		{Subject: "s", Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers, LastActiveDays: 400}},
		{Subject: "s", Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceTravellers, Areas: []string{"no spaces allowed"}}},
		{Subject: strings.Repeat("x", broadcastSubjectMax+1), Body: "b", Audience: domain.AudienceSegment{Kind: domain.AudienceNewsletter}},
	}
	for i, in := range bad {
		if msg := in.normalize(); msg == "" {
			t.Errorf("bad draft %d accepted: %+v", i, in)
		}
	}
}

func TestBroadcastTokensAndKeys(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	tok := signBroadcastToken(key, "bc_1", "u:usr_1")
	bid, rkey, err := parseBroadcastToken(key, tok)
	if err != nil || bid != "bc_1" || rkey != "u:usr_1" {
		t.Fatalf("round trip: %q %q %v", bid, rkey, err)
	}
	if _, _, err := parseBroadcastToken([]byte("another key, another key, abcdef"), tok); err == nil {
		t.Error("a token signed with another key must fail")
	}
	if _, _, err := parseBroadcastToken(key, signBroadcastToken(key, "bc_1", "x:usr_1")); err == nil {
		t.Error("unknown recipient kinds must fail")
	}
	// A user unsubscribe token isn't a broadcast token, even with the same key.
	if _, _, err := parseBroadcastToken(key, signUnsubscribeToken(key, "usr_1", topicMarketing)); err == nil {
		t.Error("a user unsubscribe token must not parse as a broadcast token")
	}
	b, r, ok := parseBroadcastIdemKey(broadcastIdemKey("bc_9", "l:lead_1"))
	if !ok || b != "bc_9" || r != "l:lead_1" {
		t.Errorf("idempotency key: %q %q %v", b, r, ok)
	}
	if _, _, ok := parseBroadcastIdemKey("booking_confirmed:bk_1"); ok {
		t.Error("other idempotency keys aren't broadcast keys")
	}
	cfg := broadcastConfigFromEnv(func(k string) string {
		return map[string]string{"BROADCAST_SEND_PER_MINUTE": "0", "BROADCAST_VERIFIED_ONLY": "true", "EMAIL_MARKETING_FROM": " News <n@news.test> "}[k]
	})
	if cfg.PerMinute != 100 || !cfg.VerifiedOnly || cfg.MarketingFrom != "News <n@news.test>" || cfg.MaxScheduleDays != 60 {
		t.Errorf("config: %+v", cfg)
	}
	if k, ok := emailCatalogByKey[emailBroadcastVendor]; !ok || emailTopicFor(k.Key, k.Category) != topicGrowthTips {
		t.Errorf("vendor broadcasts must be gated by Growth tips: %+v", k)
	}
	if emailTopicFor(emailBroadcastTraveller, postgres.EmailMarketing) != topicMarketing {
		t.Error("traveller broadcasts must be gated by News and offers")
	}
}

// The whole flow against Postgres: audience snapshot (opt-in only),
// throttled queueing on the send clock, the worker sending from the
// marketing address with the broadcast's own unsubscribe link, the
// unsubscribe page and the stats.
func TestEmailBroadcastPipeline(t *testing.T) {
	s, fm, dom := emailTestServer(t)
	ctx := context.Background()
	s.Tokens = auth.NewTokens("broadcast-test-secret")
	s.PublicAPIURL = "https://api.example.test"
	t.Setenv("EMAIL_MARKETING_FROM", "Spotto News <news@news.example.test>")
	t.Setenv("BROADCAST_SEND_PER_MINUTE", "60") // one a second
	run := newID("")
	interest := "bcint" + run
	cat := "bccat" + run

	var userIDs, leadIDs, bcIDs []string
	t.Cleanup(func() {
		s.Store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind='email.message' AND args->>'message_id' IN
			(SELECT email_id FROM email_broadcast_recipients WHERE broadcast_id = ANY($1))`, bcIDs)
		s.Store.Pool.Exec(ctx, `DELETE FROM email_broadcasts WHERE id = ANY($1)`, bcIDs)
		s.Store.Pool.Exec(ctx, `DELETE FROM public_leads WHERE id = ANY($1)`, leadIDs)
		s.Store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, userIDs)
		s.Store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id = $1`, "ven_"+run)
		s.Store.Pool.Exec(ctx, `DELETE FROM vendor_categories WHERE id = $1`, cat)
	})
	user := func(name string, role domain.Role) string {
		id := "usr_bc" + name + run
		mustOK(t, s.Store.CreateUser(ctx, domain.User{ID: id, Email: name + "@" + dom, Role: role, Interests: []string{interest}, CreatedAt: time.Now()}))
		userIDs = append(userIDs, id)
		return id
	}
	tA := user("ann", domain.RoleTraveller)
	tOut := user("out", domain.RoleTraveller) // turned News and offers off
	tSus := user("sus", domain.RoleTraveller) // suspended
	_ = user("sup", domain.RoleTraveller) // address suppressed
	mustOK(t, s.Store.AddEmailUnsubscribe(ctx, tOut, postgres.EmailMarketing, "test"))
	_, err := s.Store.Pool.Exec(ctx, `UPDATE users SET account_status='suspended' WHERE id=$1`, tSus)
	mustOK(t, err)
	mustOK(t, s.Store.AddEmailSuppression(ctx, "sup@"+dom, postgres.SuppressHardBounce, "test", "", ""))

	_, err = s.Store.Pool.Exec(ctx, `INSERT INTO vendor_categories (id, label, segment, icon) VALUES ($1, 'BC test', 'food', 'x')`, cat)
	mustOK(t, err)
	_, err = s.Store.Pool.Exec(ctx, `INSERT INTO vendors (id, name, category, status, tier) VALUES ($1, 'BC Cafe', $2, 'approved', 'growth')`, "ven_"+run, cat)
	mustOK(t, err)
	vOn := user("von", domain.RoleVendor)
	vOff := user("voff", domain.RoleVendor) // Growth tips is off by default
	_, err = s.Store.Pool.Exec(ctx, `UPDATE users SET vendor_id=$1, vendor_role='owner' WHERE id = ANY($2)`, "ven_"+run, []string{vOn, vOff})
	mustOK(t, err)
	mustOK(t, s.Store.SetNotificationPref(ctx, vOn, topicGrowthTips, true))

	lead := func(id, email string, confirmed bool) {
		leadIDs = append(leadIDs, id)
		_, err := s.Store.Pool.Exec(ctx, `INSERT INTO public_leads (id, kind, email, confirmed_at) VALUES ($1, 'newsletter', $2, CASE WHEN $3 THEN now() END)`, id, email, confirmed)
		mustOK(t, err)
	}
	lead("lead_a"+run, "reader@"+dom, true)
	lead("lead_b"+run, "READER@"+dom, true) // same person signed up twice
	lead("lead_c"+run, "maybe@"+dom, false) // never confirmed

	travSeg := domain.AudienceSegment{Kind: domain.AudienceTravellers, Interests: []string{interest}}
	if n, err := s.Store.BroadcastAudienceSize(ctx, travSeg, false); err != nil || n != 1 {
		t.Fatalf("traveller audience: %d %v, want only the opted-in active unsuppressed one", n, err)
	}
	if n, _ := s.Store.BroadcastAudienceSize(ctx, travSeg, true); n != 0 {
		t.Errorf("verified only: %d, want 0 (nobody confirmed their email)", n)
	}
	vendSeg := domain.AudienceSegment{Kind: domain.AudienceVendors, Categories: []string{cat}, Plans: []string{"growth"}}
	if n, _ := s.Store.BroadcastAudienceSize(ctx, vendSeg, false); n != 1 {
		t.Errorf("vendor audience: %d, want the owner with Growth tips on", n)
	}
	if n, _ := s.Store.BroadcastAudienceSize(ctx, domain.AudienceSegment{Kind: domain.AudienceVendors, Categories: []string{cat}, Plans: []string{"pro"}}, false); n != 0 {
		t.Errorf("plan filter: %d, want 0", n)
	}
	opts, err := s.Store.BroadcastAudienceOptions(ctx)
	mustOK(t, err)
	found := false
	for _, o := range opts["interests"] {
		found = found || o.Value == interest
	}
	if !found {
		t.Error("interest options should come from the data")
	}

	create := func(seg domain.AudienceSegment) string {
		b := domain.EmailBroadcast{ID: newID("bc_"), Subject: "Big news", Title: "Hello", Body: "Para one\n\nPara two",
			ButtonLabel: "See it", ButtonURL: "https://spotto.example/news", Audience: seg}
		mustOK(t, s.Store.CreateEmailBroadcast(ctx, b))
		bcIDs = append(bcIDs, b.ID)
		return b.ID
	}

	// Travellers: send now.
	bid := create(travSeg)
	n, err := s.Store.StartEmailBroadcast(ctx, bid, domain.BroadcastDraft, time.Now(), false)
	if err != nil || n != 1 {
		t.Fatalf("start: %d %v", n, err)
	}
	if _, err := s.Store.StartEmailBroadcast(ctx, bid, domain.BroadcastDraft, time.Now(), false); err != postgres.ErrBroadcastState {
		t.Errorf("second start: %v, want ErrBroadcastState", err)
	}
	if err := s.Store.UpdateEmailBroadcastDraft(ctx, domain.EmailBroadcast{ID: bid, Subject: "x"}); err != postgres.ErrBroadcastState {
		t.Errorf("editing a sending broadcast: %v", err)
	}
	now := time.Now()
	queued, err := s.RunEmailBroadcasts(ctx, now)
	mustOK(t, err)
	if queued < 1 {
		t.Fatalf("queued %d", queued)
	}
	var emailID, idem, key, cat2 string
	var jobAt time.Time
	var prio int
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT m.id, m.idempotency_key, m.email_key, m.category, j.scheduled_at, j.priority
		FROM email_broadcast_recipients r JOIN email_messages m ON m.id = r.email_id
		JOIN river_job j ON j.kind='email.message' AND j.args->>'message_id' = m.id
		WHERE r.broadcast_id=$1`, bid).Scan(&emailID, &idem, &key, &cat2, &jobAt, &prio))
	if key != emailBroadcastTraveller || cat2 != postgres.EmailMarketing || prio != 4 || idem != broadcastIdemKey(bid, "u:"+tA) {
		t.Errorf("queued email: key=%s cat=%s prio=%d idem=%s", key, cat2, prio, idem)
	}
	b, err := s.Store.EmailBroadcast(ctx, bid)
	mustOK(t, err)
	if b.Status != domain.BroadcastSent || b.Recipients != 1 || b.Stats.Waiting != 1 {
		t.Errorf("after queueing: status=%s recipients=%d stats=%+v", b.Status, b.Recipients, b.Stats)
	}

	// The worker sends it from the marketing address with the broadcast's
	// own unsubscribe link in the header and footer.
	w := &emailMessageWorker{s: s}
	mustOK(t, w.Work(ctx, emailJob(emailID, 1, 10)))
	if fm.count() != 1 {
		t.Fatalf("sent %d", fm.count())
	}
	msg := fm.sent[0]
	if msg.From != "Spotto News <news@news.example.test>" || msg.To != "ann@"+dom {
		t.Errorf("from %q to %q", msg.From, msg.To)
	}
	lu := msg.Headers["List-Unsubscribe"]
	if !strings.Contains(lu, broadcastUnsubscribePath+"?token=") || msg.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("headers: %v", msg.Headers)
	}
	if !strings.Contains(msg.HTML, "Para two") || !strings.Contains(msg.HTML, "Unsubscribe from these emails") ||
		!strings.Contains(msg.HTML, emailPreferencesPath) || strings.Contains(msg.HTML, `data-footer-links`) {
		t.Errorf("body is missing content or footer links")
	}

	// One-click unsubscribe from the header link.
	link := strings.TrimSuffix(strings.TrimPrefix(lu, "<"), ">")
	u, _ := url.Parse(link)
	h := http.HandlerFunc(s.handleBroadcastUnsubscribe)
	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, u.RequestURI(), nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "news and offers") {
		t.Fatalf("GET page: %d", get.Code)
	}
	if off, _ := s.Store.EmailUnsubscribed(ctx, tA, topicMarketing); off {
		t.Fatal("a GET must not unsubscribe anyone")
	}
	post := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, u.RequestURI(), strings.NewReader("List-Unsubscribe=One-Click"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(post, req)
	if post.Code != http.StatusOK || !strings.Contains(post.Body.String(), "unsubscribed") {
		t.Fatalf("POST: %d %s", post.Code, post.Body.String())
	}
	if off, _ := s.Store.EmailUnsubscribed(ctx, tA, topicMarketing); !off {
		t.Error("News and offers should be off now")
	}
	b, _ = s.Store.EmailBroadcast(ctx, bid)
	if b.Stats.Sent != 1 || b.Stats.Unsubscribed != 1 || b.Stats.Waiting != 0 {
		t.Errorf("stats after send and unsubscribe: %+v", b.Stats)
	}
	if n, _ := s.Store.BroadcastAudienceSize(ctx, travSeg, false); n != 0 {
		t.Errorf("unsubscribed traveller still in the audience: %d", n)
	}
	// A tampered token is refused.
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodGet, broadcastUnsubscribePath+"?token=abc.def", nil))
	if bad.Code != http.StatusBadRequest {
		t.Errorf("bad token: %d", bad.Code)
	}

	// Newsletter: scheduled, deduped by address, confirmed only, throttled.
	nid := create(domain.AudienceSegment{Kind: domain.AudienceNewsletter})
	mustOK(t, s.Store.ScheduleEmailBroadcast(ctx, nid, time.Now().Add(time.Hour)))
	if q, _ := s.RunEmailBroadcasts(ctx, time.Now()); q != 0 {
		t.Errorf("a broadcast scheduled for later must not start: queued %d", q)
	}
	_, err = s.Store.Pool.Exec(ctx, `UPDATE email_broadcasts SET scheduled_at = now() - interval '1 second' WHERE id=$1`, nid)
	mustOK(t, err)
	_, err = s.RunEmailBroadcasts(ctx, time.Now())
	mustOK(t, err)
	var mine, other int
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE lead_id = ANY($2)), count(*) FILTER (WHERE NOT lead_id = ANY($2))
		FROM email_broadcast_recipients WHERE broadcast_id=$1`, nid, leadIDs).Scan(&mine, &other))
	if mine != 1 {
		t.Errorf("newsletter recipients from this test: %d, want 1 (deduped, confirmed only)", mine)
	}
	nb, _ := s.Store.EmailBroadcast(ctx, nid)
	if nb.Recipients != mine+other {
		t.Errorf("recipients %d, rows %d", nb.Recipients, mine+other)
	}

	// The send clock spaces jobs out and holds the pace across passes.
	vid := create(vendSeg)
	_, err = s.Store.StartEmailBroadcast(ctx, vid, domain.BroadcastDraft, time.Now(), false)
	mustOK(t, err)
	// Pretend the clock is already well ahead: nothing more fits now.
	_, err = s.Store.Pool.Exec(ctx, `UPDATE email_broadcasts SET next_send_at = now() + interval '10 minutes' WHERE id=$1`, vid)
	mustOK(t, err)
	q, more, err := s.Store.QueueBroadcastBatch(ctx, vid, time.Now(), time.Second, broadcastLookahead, 100,
		func(r domain.BroadcastRecipient) postgres.NewEmail { return postgres.NewEmail{} })
	if err != nil || q != 0 || !more {
		t.Errorf("ahead of the clock: queued %d more %v err %v", q, more, err)
	}

	// Stop: the rest is not sent and counts as not sent.
	if st, err := s.Store.CancelEmailBroadcast(ctx, vid); err != nil || st != domain.BroadcastStopped {
		t.Fatalf("stop: %q %v", st, err)
	}
	vb, _ := s.Store.EmailBroadcast(ctx, vid)
	if vb.Stats.NotSent != 1 || vb.Stats.Waiting != 0 {
		t.Errorf("stopped stats: %+v", vb.Stats)
	}
	if q, _, _ := s.Store.QueueBroadcastBatch(ctx, vid, time.Now().Add(time.Hour), time.Second, broadcastLookahead, 100,
		func(r domain.BroadcastRecipient) postgres.NewEmail { return postgres.NewEmail{} }); q != 0 {
		t.Errorf("a stopped broadcast queued %d", q)
	}
}
