// Package payhere talks to PayHere (payhere.lk), the Sri Lankan payment
// gateway used for vendor subscriptions and saved cards.
//
// The money flow never trusts the browser or the app: checkout fields are
// signed here with the merchant secret, and a payment only counts once
// PayHere's server-to-server notify callback arrives with a valid md5sig
// (VerifyNotify). Card numbers never touch Spotto: PayHere's own page or SDK
// collects them and hands back a customer_token.
package payhere

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/upstream"
)

// Config holds merchant credentials. MerchantID/MerchantSecret sign checkout
// and verify callbacks; AppID/AppSecret (a PayHere "Business App") are only
// needed for server-to-server APIs such as cancelling a subscription.
type Config struct {
	MerchantID     string
	MerchantSecret string
	// AppMerchantSecret is the secret PayHere issues for the whitelisted
	// mobile app (Integrations > Add Domain/App > App). Payments started
	// from the app's SDK are signed with it instead of MerchantSecret.
	AppMerchantSecret string
	Sandbox           bool
	AppID             string
	AppSecret         string
	// BaseURL overrides the PayHere API host (used in tests).
	BaseURL string
	// HTTPClient overrides the default HTTP client (used in tests).
	HTTPClient *http.Client
}

// Client is safe for concurrent use. A nil *Client means PayHere isn't
// configured; callers check Configured() and report 503.
type Client struct {
	cfg        Config
	httpClient *http.Client

	mu          sync.Mutex
	token       string
	tokenExpiry time.Time
}

// New returns nil when the merchant credentials are missing.
func New(cfg Config) *Client {
	if cfg.MerchantID == "" || cfg.MerchantSecret == "" {
		return nil
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{cfg: cfg, httpClient: hc}
}

func (c *Client) Configured() bool { return c != nil }

// CanManageSubscriptions reports whether the Business App credentials needed
// to cancel subscriptions server-side are set.
func (c *Client) CanManageSubscriptions() bool {
	return c != nil && c.cfg.AppID != "" && c.cfg.AppSecret != ""
}

// CanCharge reports whether the Business App credentials needed to charge
// saved customer tokens via the PayHere Charging API are set.
func (c *Client) CanCharge() bool {
	return c.CanManageSubscriptions()
}

func (c *Client) MerchantID() string { return c.cfg.MerchantID }
func (c *Client) Sandbox() bool      { return c.cfg.Sandbox }

func (c *Client) baseURL() string {
	if c.cfg.BaseURL != "" {
		return strings.TrimRight(c.cfg.BaseURL, "/")
	}
	if c.cfg.Sandbox {
		return "https://sandbox.payhere.lk"
	}
	return "https://www.payhere.lk"
}

// CheckoutURL is where the vendor's browser POSTs the signed checkout form.
func (c *Client) CheckoutURL() string { return c.baseURL() + "/pay/checkout" }

// FormatAmount renders cents the way PayHere hashes and compares amounts:
// two decimals, no thousands separator ("2900.00").
func FormatAmount(cents int64) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// ParseAmount converts PayHere's "2900.00" back to cents.
func ParseAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > 2 {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	return w*100 + f, nil
}

func md5Upper(s string) string {
	sum := md5.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// CheckoutHash signs a checkout or SDK payment request:
// UPPER(MD5(merchant_id + order_id + amount + currency + UPPER(MD5(secret)))).
func (c *Client) CheckoutHash(orderID string, amountCents int64, currency string) string {
	return md5Upper(c.cfg.MerchantID + orderID + FormatAmount(amountCents) + currency + md5Upper(c.cfg.MerchantSecret))
}

// Notification is PayHere's server-to-server callback (notify_url), sent as
// a form POST for every payment, renewal and preapproval.
type Notification struct {
	MerchantID      string
	OrderID         string
	PaymentID       string
	SubscriptionID  string
	Amount          string // payhere_amount, e.g. "2900.00"
	Currency        string
	StatusCode      int // 2 success, 0 pending, -1 cancelled, -2 failed, -3 chargedback
	StatusMessage   string
	Method          string // VISA, MASTER, AMEX ...
	CardHolderName  string
	CardNo          string // masked, e.g. ************4564
	CardExpiry      string // MM/YY
	CustomerToken   string // preapproval only
	Recurring       bool
	ItemRecStatus   string // recurring: 0 active, -1 cancelled, 1 completed, -2 failed
	ItemRecDateNext string
	md5sig          string
	Raw             map[string]string
}

// Payment status codes from PayHere.
const (
	StatusSuccess     = 2
	StatusPending     = 0
	StatusCancelled   = -1
	StatusFailed      = -2
	StatusChargedBack = -3
)

// ParseNotification reads the callback fields. It does not verify them.
func ParseNotification(form url.Values) (Notification, error) {
	code, err := strconv.Atoi(strings.TrimSpace(form.Get("status_code")))
	if err != nil {
		return Notification{}, errors.New("payhere: missing status_code")
	}
	raw := make(map[string]string, len(form))
	for k := range form {
		if k == "md5sig" {
			continue
		}
		raw[k] = form.Get(k)
	}
	return Notification{
		MerchantID:      form.Get("merchant_id"),
		OrderID:         form.Get("order_id"),
		PaymentID:       form.Get("payment_id"),
		SubscriptionID:  form.Get("subscription_id"),
		Amount:          form.Get("payhere_amount"),
		Currency:        form.Get("payhere_currency"),
		StatusCode:      code,
		StatusMessage:   form.Get("status_message"),
		Method:          form.Get("method"),
		CardHolderName:  form.Get("card_holder_name"),
		CardNo:          form.Get("card_no"),
		CardExpiry:      form.Get("card_expiry"),
		CustomerToken:   form.Get("customer_token"),
		Recurring:       form.Get("recurring") == "1",
		ItemRecStatus:   form.Get("item_rec_status"),
		ItemRecDateNext: form.Get("item_rec_date_next"),
		md5sig:          form.Get("md5sig"),
		Raw:             raw,
	}, nil
}

// ErrBadSignature means the callback wasn't signed with our merchant secret
// (forged, or for another merchant).
var ErrBadSignature = errors.New("payhere: notification signature mismatch")

// VerifyNotify checks md5sig =
// UPPER(MD5(merchant_id + order_id + payhere_amount + payhere_currency + status_code + UPPER(MD5(secret)))),
// accepting the web (domain) secret or the mobile app's secret, since
// PayHere signs each payment with the secret of the domain/app it started
// from.
func (c *Client) VerifyNotify(n Notification) error {
	if n.MerchantID != c.cfg.MerchantID || n.OrderID == "" {
		return ErrBadSignature
	}
	got := []byte(strings.ToUpper(n.md5sig))
	for _, secret := range []string{c.cfg.MerchantSecret, c.cfg.AppMerchantSecret} {
		if secret == "" {
			continue
		}
		want := md5Upper(n.MerchantID + n.OrderID + n.Amount + n.Currency + strconv.Itoa(n.StatusCode) + md5Upper(secret))
		if subtle.ConstantTimeCompare([]byte(want), got) == 1 {
			return nil
		}
	}
	return ErrBadSignature
}

// SignForTest returns the md5sig PayHere would send, for tests that need a
// valid callback.
func (c *Client) SignForTest(form url.Values) string {
	return md5Upper(form.Get("merchant_id") + form.Get("order_id") + form.Get("payhere_amount") +
		form.Get("payhere_currency") + form.Get("status_code") + md5Upper(c.cfg.MerchantSecret))
}

// accessToken gets (and caches) a client-credentials token for the merchant
// APIs.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.tokenExpiry) {
		return c.token, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/merchant/v1/oauth/token",
		strings.NewReader(url.Values{"grant_type": {"client_credentials"}}.Encode()))
	if err != nil {
		return "", fmt.Errorf("payhere oauth: build request: %w", err)
	}
	req.SetBasicAuth(c.cfg.AppID, c.cfg.AppSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("payhere oauth: request: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		// A 401 here means PayHere refused the Business App id/secret
		// (wrong pair, or sandbox vs live mismatch).
		return "", fmt.Errorf("payhere oauth: HTTP %d: %s", res.StatusCode, upstream.Message(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", errors.New("payhere oauth: no access token in response")
	}
	c.token = out.AccessToken
	// Renew a minute early so a request never goes out with a stale token.
	c.tokenExpiry = time.Now().Add(time.Duration(out.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

// CancelSubscription stops future renewals of a recurring payment.
func (c *Client) CancelSubscription(ctx context.Context, subscriptionID string) error {
	if !c.CanManageSubscriptions() {
		return errors.New("payhere: cancel subscription: Business App credentials not configured (PAYHERE_APP_ID/PAYHERE_APP_SECRET)")
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return fmt.Errorf("payhere cancel subscription %s: %w", subscriptionID, err)
	}
	b, _ := json.Marshal(map[string]string{"subscription_id": subscriptionID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/merchant/v1/subscription/cancel", strings.NewReader(string(b)))
	if err != nil {
		return fmt.Errorf("payhere cancel subscription %s: build request: %w", subscriptionID, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("payhere cancel subscription %s: request: %w", subscriptionID, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var out struct {
		Status int    `json:"status"`
		Msg    string `json:"msg"`
	}
	if err := json.Unmarshal(body, &out); err != nil && res.StatusCode == http.StatusOK {
		return fmt.Errorf("payhere cancel subscription %s: unreadable response: %w", subscriptionID, err)
	}
	if res.StatusCode != http.StatusOK || out.Status != 1 {
		return fmt.Errorf("payhere cancel subscription %s: HTTP %d, status %d: %s", subscriptionID, res.StatusCode, out.Status, upstream.Message(body))
	}
	return nil
}

// ErrChargeFailed indicates PayHere's Charging API rejected or failed to
// process a saved-card charge.
var ErrChargeFailed = errors.New("payhere: charge failed")

// ErrChargePending means PayHere accepted the charge request but has not
// reported a final result (payment status_code 0, or none at all). The
// signed notify to notify_url settles it; don't mark the booking paid or
// failed from the API response alone. The returned ChargeResult is filled in.
var ErrChargePending = errors.New("payhere: charge pending")

// missingChargeFields names the required ChargeRequest fields that are
// empty, for an error a developer can act on (never their values: the
// customer token is a saved-card credential).
func missingChargeFields(req ChargeRequest) string {
	var m []string
	if req.OrderID == "" {
		m = append(m, "order id")
	}
	if req.Items == "" {
		m = append(m, "items")
	}
	if req.Currency == "" {
		m = append(m, "currency")
	}
	if req.AmountCents <= 0 {
		m = append(m, "a positive amount")
	}
	if req.CustomerToken == "" {
		m = append(m, "customer token")
	}
	return strings.Join(m, ", ")
}

// ChargeItem is an optional line item in a Charging API request.
type ChargeItem struct {
	Name       string  `json:"name"`
	Number     string  `json:"number,omitempty"`
	Quantity   int     `json:"quantity"`
	UnitAmount float64 `json:"unit_amount"`
}

// ChargeRequest describes an on-demand charge against a preapproved
// customer_token via PayHere's Charging API.
type ChargeRequest struct {
	OrderID       string
	Items         string
	Currency      string
	AmountCents   int64
	CustomerToken string
	Custom1       string
	Custom2       string
	NotifyURL     string
	ItemList      []ChargeItem
}

// ChargeResult holds the parsed response from PayHere's Charging API.
type ChargeResult struct {
	Status   int    `json:"status"`
	Msg      string `json:"msg"`
	OrderID  string `json:"order_id"`
	Items    string `json:"items"`
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
	Custom1  string `json:"custom_1,omitempty"`
	Custom2  string `json:"custom_2,omitempty"`
	// PaymentID is PayHere's own payment id (what refunds and the merchant
	// portal use), and StatusCode its payment result: 2 success, 0 pending,
	// -1 cancelled, -2 failed, -3 charged back.
	PaymentID     string `json:"payment_id,omitempty"`
	StatusCode    int    `json:"status_code"`
	StatusMessage string `json:"status_message,omitempty"`
}

// Charge executes an on-demand payment against a saved customer_token using
// PayHere's Charging API (POST /merchant/v1/payment/charge).
func (c *Client) Charge(ctx context.Context, req ChargeRequest) (ChargeResult, error) {
	if !c.CanCharge() {
		return ChargeResult{}, errors.New("payhere: charge: Business App credentials not configured (PAYHERE_APP_ID/PAYHERE_APP_SECRET)")
	}
	if missing := missingChargeFields(req); missing != "" {
		return ChargeResult{}, fmt.Errorf("payhere: charge order %s: missing %s", req.OrderID, missing)
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return ChargeResult{}, fmt.Errorf("payhere charge %s: %w", req.OrderID, err)
	}
	payload := struct {
		Type          string       `json:"type"`
		OrderID       string       `json:"order_id"`
		Items         string       `json:"items"`
		Currency      string       `json:"currency"`
		Amount        json.Number  `json:"amount"`
		CustomerToken string       `json:"customer_token"`
		Custom1       string       `json:"custom_1,omitempty"`
		Custom2       string       `json:"custom_2,omitempty"`
		NotifyURL     string       `json:"notify_url,omitempty"`
		ItemList      []ChargeItem `json:"itemList,omitempty"`
	}{
		Type:          "PAYMENT",
		OrderID:       req.OrderID,
		Items:         req.Items,
		Currency:      req.Currency,
		Amount:        json.Number(FormatAmount(req.AmountCents)),
		CustomerToken: req.CustomerToken,
		Custom1:       req.Custom1,
		Custom2:       req.Custom2,
		NotifyURL:     req.NotifyURL,
		ItemList:      req.ItemList,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return ChargeResult{}, fmt.Errorf("payhere charge %s: encode request: %w", req.OrderID, err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/merchant/v1/payment/charge", strings.NewReader(string(b)))
	if err != nil {
		return ChargeResult{}, fmt.Errorf("payhere charge %s: build request: %w", req.OrderID, err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	res, err := c.httpClient.Do(httpReq)
	if err != nil {
		return ChargeResult{}, fmt.Errorf("payhere charge %s: request: %w", req.OrderID, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var out struct {
		Status int    `json:"status"`
		Msg    string `json:"msg"`
		Data   struct {
			OrderID  string      `json:"order_id"`
			Items    string      `json:"items"`
			Currency string      `json:"currency"`
			Amount   json.Number `json:"amount"`
			Custom1  string      `json:"custom_1"`
			Custom2  string      `json:"custom_2"`
			// payment_id is a number in PayHere's response; json.Number
			// keeps it exact whether it arrives as a number or a string.
			PaymentID     json.Number `json:"payment_id"`
			StatusCode    *int        `json:"status_code"`
			StatusMessage string      `json:"status_message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return ChargeResult{}, fmt.Errorf("payhere charge %s: HTTP %d, unreadable response (%s): %w", req.OrderID, res.StatusCode, upstream.Message(body), err)
	}
	if res.StatusCode != http.StatusOK || out.Status != 1 {
		return ChargeResult{}, fmt.Errorf("%w: order %s: HTTP %d, status %d: %s", ErrChargeFailed, req.OrderID, res.StatusCode, out.Status, upstream.Message([]byte(out.Msg)))
	}
	result := ChargeResult{
		Status:        out.Status,
		Msg:           out.Msg,
		OrderID:       out.Data.OrderID,
		Items:         out.Data.Items,
		Currency:      out.Data.Currency,
		Amount:        out.Data.Amount.String(),
		Custom1:       out.Data.Custom1,
		Custom2:       out.Data.Custom2,
		PaymentID:     out.Data.PaymentID.String(),
		StatusMessage: out.Data.StatusMessage,
	}
	// status:1 only means the API call was accepted; the payment's own
	// result is data.status_code.
	if out.Data.StatusCode == nil {
		return result, fmt.Errorf("%w: order %s: no status_code in response", ErrChargePending, req.OrderID)
	}
	result.StatusCode = *out.Data.StatusCode
	switch result.StatusCode {
	case 2:
		return result, nil
	case 0:
		return result, fmt.Errorf("%w: order %s: %s", ErrChargePending, req.OrderID, result.StatusMessage)
	default:
		return result, fmt.Errorf("%w: order %s: status_code %d %s", ErrChargeFailed, req.OrderID, result.StatusCode, result.StatusMessage)
	}
}
