package api

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The Connect tab, the order list, and the support screens.
//
// Everything here was a 404 the app called anyway. The screens did not show an
// error when they got one — they do `query.data ?? []` — so each of these was
// a feature that looked empty rather than broken, which is why none of them
// was ever reported.

type CustomerHandler struct {
	me    *store.Me
	realm string
	log   *slog.Logger
}

// realm is what the walled-garden probe answers with, so a phone can tell
// "on a NetLink SSID, not signed in" apart from "no internet at all".
func NewCustomerHandler(me *store.Me, realm string, log *slog.Logger) *CustomerHandler {
	return &CustomerHandler{me: me, realm: realm, log: log}
}

func (h *CustomerHandler) Register(mux *http.ServeMux, verifier Verifier) {
	authed := Authenticated(verifier)
	app := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceApp)(next))
	}

	mux.Handle("GET /v1/network/session", app(http.HandlerFunc(h.session)))

	// No token, deliberately. The whole point is to be reachable from inside
	// the walled garden by a phone that is not signed in — and it is in
	// provision/garden.go's allow-list for exactly that reason.
	mux.HandleFunc("GET /v1/network/probe", h.probe)

	mux.Handle("GET /v1/orders", app(http.HandlerFunc(h.orders)))
	mux.Handle("POST /v1/orders/{id}/cancel", app(http.HandlerFunc(h.cancelOrder)))

	mux.Handle("GET /v1/support/faqs", app(http.HandlerFunc(h.faqs)))
	mux.Handle("GET /v1/support/tickets", app(http.HandlerFunc(h.tickets)))
	mux.Handle("POST /v1/support/tickets", app(http.HandlerFunc(h.createTicket)))
}

// ─── Connect ─────────────────────────────────────────────────────────────

type networkSessionResponse struct {
	SessionID      string `json:"sessionId"`
	CardID         string `json:"cardId"`
	NetworkName    string `json:"networkName"`
	RouterID       string `json:"routerId"`
	StartedAt      string `json:"startedAt"`
	InputOctets    int64  `json:"inputOctets"`
	OutputOctets   int64  `json:"outputOctets"`
	SessionSeconds int64  `json:"sessionSeconds"`
	FramedIP       string `json:"framedIpAddress,omitempty"`
	UploadBps      int64  `json:"uploadBps"`
	DownloadBps    int64  `json:"downloadBps"`

	// CostWeightBps is how much of the card's balance one byte here spends.
	// 10000 is 1.0, and is what the app sees everywhere until an admin turns
	// weighting on.
	CostWeightBps int `json:"costWeightBps"`

	// DataLeftHere is what the remaining balance is worth in REAL bytes at
	// this operator, which at a weight above 1.0 is less than the balance.
	//
	// Computed here rather than in the app, because the division has to match
	// the one the login does when it tells the router how much to allow. Two
	// implementations of that would drift, and the phone would promise an
	// amount the router does not honour.
	DataLeftHere *int64 `json:"dataLeftHere"`
}

// session answers {"session": null} when nothing is connected.
//
// Null rather than 404: "you are not connected" is the ordinary state of this
// screen, not a failure, and an error code here would make the Connect tab
// show a red banner to every customer sitting at home on their own wifi.
func (h *CustomerHandler) session(w http.ResponseWriter, r *http.Request) {
	s, err := h.me.LiveSessionFor(r.Context(), UserIDOf(r.Context()))
	if errors.Is(err, store.ErrNoSuchRow) {
		OK(w, map[string]any{"session": nil})
		return
	}
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	OK(w, map[string]any{"session": networkSessionResponse{
		SessionID:      s.SessionID,
		CardID:         s.CardID.String(),
		NetworkName:    s.NetworkName,
		RouterID:       s.RouterID.String(),
		StartedAt:      s.StartedAt.UTC().Format(time.RFC3339),
		InputOctets:    s.InBytes,
		OutputOctets:   s.OutBytes,
		SessionSeconds: s.Seconds,
		FramedIP:       s.FramedIP,
		UploadBps:      s.UploadBps,
		DownloadBps:    s.DownloadBps,
		CostWeightBps:  s.CostWeightBps,
		DataLeftHere:   dataLeftHere(s.DataRemaining, s.CostWeightBps),
	}})
}

// probe is the cheapest endpoint in the system and exists to be reached.
//
// A phone inside the walled garden can reach this and nothing else. Answering
// it is how the Connect tab tells "you are on a NetLink hotspot but not
// signed in" apart from "this phone has no internet", which are the same
// blank screen otherwise and need opposite advice.
func (h *CustomerHandler) probe(w http.ResponseWriter, r *http.Request) {
	OK(w, map[string]any{"reachable": true, "realm": h.realm})
}

// ─── Orders ──────────────────────────────────────────────────────────────

type orderSummaryResponse struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	PackageID     string `json:"packageId,omitempty"`
	PackageName   string `json:"packageName"`
	Quantity      int    `json:"quantity"`
	UnitPrice     money  `json:"unitPrice"`
	Total         money  `json:"total"`
	PaymentMethod string `json:"paymentMethodId"`
	IsTopUp       bool   `json:"isTopUp"`
	CardID        string `json:"cardId,omitempty"`
	FailureCode   string `json:"failureCode,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

func toOrderSummary(s store.OrderSummary) orderSummaryResponse {
	out := orderSummaryResponse{
		ID:            s.ID.String(),
		Status:        s.Status,
		PackageName:   s.PackageName,
		Quantity:      s.Quantity,
		UnitPrice:     money{Amount: s.UnitMinor, Currency: s.Currency},
		Total:         money{Amount: s.TotalMinor, Currency: s.Currency},
		PaymentMethod: s.Method,
		IsTopUp:       s.IsTopUp,
		FailureCode:   s.FailureCode,
		CreatedAt:     s.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:     s.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if s.PackageID != nil {
		out.PackageID = s.PackageID.String()
	}
	if s.CardID != nil {
		out.CardID = s.CardID.String()
	}
	return out
}

func (h *CustomerHandler) orders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	list, next, err := h.me.Orders(ctx, UserIDOf(ctx), localeOf(r),
		r.URL.Query().Get("status"), r.URL.Query().Get("cursor"), limitOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := make([]orderSummaryResponse, 0, len(list))
	for _, s := range list {
		out = append(out, toOrderSummary(s))
	}
	OK(w, page[orderSummaryResponse]{Items: out, NextCursor: next})
}

// cancelOrder stops an order that has not been paid.
//
// Returns the order, because the app replaces its copy with whatever comes
// back and a bare 204 would leave the payment screen showing "pending" on
// something it has just cancelled.
func (h *CustomerHandler) cancelOrder(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "That order does not exist.")
		return
	}

	ctx := r.Context()
	userID := UserIDOf(ctx)

	switch err := h.me.CancelOrder(ctx, userID, id); {
	case err == nil:
		// fall through and read it back

	case errors.Is(err, store.ErrOrderNotCancellable):
		// Specific, because the next step differs. An order already paid is
		// a refund question for support, not something to tap again.
		Fail(w, r, OrderNotFulfillable,
			"This order has already been paid and cannot be cancelled here. Contact support.")
		return

	default:
		h.fail(w, r, err)
		return
	}

	o, err := h.me.Order(ctx, userID, id, localeOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toOrderSummary(o))
}

// ─── Support ─────────────────────────────────────────────────────────────

type faqResponse struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Category string `json:"category"`
}

// The FAQs are served from here rather than from a table.
//
// They are editorial copy: they change when somebody rewrites them, not when
// a customer does something. A table would mean every correction is a deploy
// AND a database write instead of just a deploy, and would invite a half-built
// admin screen for editing them.
//
// Arabic first, because that is the market. Each answer says what the customer
// should actually do, not what the system does.
var faqsAr = []faqResponse{
	{"code-what", "ما هو رمز نتلينك؟",
		"رمز واحد يعمل في كل مواقع نتلينك في اليمن. تشتريه مرة واحدة، ورصيدك يبقى معك أينما اتصلت.",
		"account"},
	{"connect-how", "كيف أتصل؟",
		"اختر شبكة نتلينك من قائمة الواي فاي، ثم أدخل رمزك في الصفحة التي تظهر. لا تحتاج إلى إدخاله مرة أخرى في نفس الجهاز.",
		"connecting"},
	{"balance-shared", "هل رصيدي يعمل في كل المواقع؟",
		"نعم. الرصيد مشترك بين كل مواقع نتلينك، وليس لكل موقع رصيد منفصل.",
		"connecting"},
	{"buy-how", "كيف أشتري باقة؟",
		"من شاشة الباقات، اختر الباقة ثم طريقة الدفع. يصلك الرمز فور اكتمال الدفع ويُحفظ في التطبيق.",
		"buying"},
	{"topup", "ماذا يحدث عند إضافة رصيد؟",
		"يُضاف الرصيد الجديد إلى ما تبقى لديك. لا تفقد ما لم تستهلكه.",
		"buying"},
	{"payment-failed", "دفعت ولم يصلني الرمز",
		"افتح شاشة النشاط وتحقق من حالة الطلب. إن بقي معلقًا أكثر من بضع دقائق، تواصل معنا ومعك رقم الطلب.",
		"payment"},
	{"code-lost", "فقدت رمزي",
		"الرمز محفوظ في التطبيق ويظهر في شاشة «رمزي» حتى بدون إنترنت.",
		"account"},
	{"delete-account", "كيف أحذف حسابي؟",
		"من شاشة حسابي، اضغط حذف الحساب. يبقى الحساب ثلاثين يومًا قبل الحذف النهائي، وتسجيل الدخول خلالها يلغي الطلب.",
		"account"},
}

var faqsEn = []faqResponse{
	{"code-what", "What is a NetLink code?",
		"One code that works at every NetLink location in Yemen. You buy it once, and your balance follows you wherever you connect.",
		"account"},
	{"connect-how", "How do I connect?",
		"Pick a NetLink network from your wifi list, then enter your code on the page that appears. The same device will not ask again.",
		"connecting"},
	{"balance-shared", "Does my balance work everywhere?",
		"Yes. One balance is shared across every NetLink location rather than a separate one per site.",
		"connecting"},
	{"buy-how", "How do I buy a package?",
		"From the Packages screen, choose a package and a payment method. Your code arrives as soon as payment completes and is saved in the app.",
		"buying"},
	{"topup", "What happens when I top up?",
		"The new balance is added to what you have left. You do not lose what you have not used.",
		"buying"},
	{"payment-failed", "I paid but got no code",
		"Open the Activity screen and check the order's status. If it is still pending after a few minutes, contact us with the order number.",
		"payment"},
	{"code-lost", "I lost my code",
		"It is saved in the app and shown on the My Code screen, even with no internet.",
		"account"},
	{"delete-account", "How do I delete my account?",
		"On the My Account screen, tap Delete Account. The account stays for thirty days before it is removed, and signing in during that time cancels the request.",
		"account"},
}

func (h *CustomerHandler) faqs(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(strings.ToLower(localeOf(r)), "en") {
		OK(w, faqsEn)
		return
	}
	OK(w, faqsAr)
}

type ticketResponse struct {
	ID        string `json:"id"`
	Reference string `json:"reference"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
}

func toTicket(t store.Ticket) ticketResponse {
	return ticketResponse{
		ID:        t.ID.String(),
		Reference: t.Reference,
		Status:    t.Status,
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (h *CustomerHandler) tickets(w http.ResponseWriter, r *http.Request) {
	list, err := h.me.Tickets(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := make([]ticketResponse, 0, len(list))
	for _, t := range list {
		out = append(out, toTicket(t))
	}
	OK(w, out)
}

type createTicketRequest struct {
	Subject  string `json:"subject"`
	Body     string `json:"body"`
	Category string `json:"category"`
	OrderID  string `json:"orderId"`
	CardID   string `json:"cardId"`

	// Bare base64 of a JPEG or PNG, no data: prefix — the same shape as
	// photoRequest, because the app produces both the same way.
	Screenshot string `json:"screenshot"`
}

var ticketCategories = map[string]bool{
	"account": true, "buying": true, "connecting": true,
	"payment": true, "supplier": true,
}

func (h *CustomerHandler) createTicket(w http.ResponseWriter, r *http.Request) {
	// Large enough for a screenshot. A ticket without one is a few hundred
	// bytes, so this ceiling costs nothing in the ordinary case.
	var body createTicketRequest
	if !decodeUpTo(w, r, &body, maxScreenshotUpload*4/3+4<<10) {
		return
	}

	body.Subject = strings.TrimSpace(body.Subject)
	body.Body = strings.TrimSpace(body.Body)

	fields := map[string]string{}
	if body.Subject == "" {
		fields["subject"] = "required"
	} else if len(body.Subject) > 200 {
		fields["subject"] = "is too long"
	}
	if body.Body == "" {
		fields["body"] = "required"
	} else if len(body.Body) > 5000 {
		// Bounded because this is free text from the internet that a person
		// has to read. Five thousand characters is several screens already.
		fields["body"] = "is too long"
	}
	if !ticketCategories[body.Category] {
		fields["category"] = "must be account, buying, connecting, payment or supplier"
	}
	if len(fields) > 0 {
		FailWith(w, r, ValidationFailed, "Please check what you entered.", fields)
		return
	}

	t := store.NewTicket{
		UserID:   UserIDOf(r.Context()),
		Subject:  body.Subject,
		Body:     body.Body,
		Category: body.Category,
	}

	// A screenshot is optional, and a bad one must not cost the customer his
	// message. He is already writing to support because something is wrong;
	// losing five hundred words of explanation because the attachment would
	// not decode is the worst moment to be strict. So the ticket is refused
	// only for what makes it unreadable, and the picture is the one part
	// worth refusing on its own terms — it is what staff will open.
	if body.Screenshot != "" {
		if len(body.Screenshot) > maxScreenshotUpload*4/3 {
			FailWith(w, r, ValidationFailed, "That screenshot is too large.",
				map[string]string{"screenshot": "must be smaller than 3 MB"})
			return
		}
		raw, err := base64.StdEncoding.DecodeString(body.Screenshot)
		if err != nil {
			FailWith(w, r, ValidationFailed, "That file is not an image we can use.",
				map[string]string{"screenshot": "must be base64"})
			return
		}
		shot, err := reencodeScreenshot(raw)
		switch {
		case errors.Is(err, errAvatarTooLarge):
			FailWith(w, r, ValidationFailed, "That screenshot is too big.",
				map[string]string{"screenshot": "must be at most 1440 by 1440"})
			return
		case err != nil:
			FailWith(w, r, ValidationFailed, "That file is not an image we can use.",
				map[string]string{"screenshot": "must be a JPEG or PNG"})
			return
		}
		t.Screenshot = shot
	}

	// The attachments are optional and are not verified to belong to the
	// caller. They are a hint for support, not an authorisation — the foreign
	// keys stop a made-up id, and a real id belonging to somebody else buys
	// an attacker nothing they cannot already type into the message.
	if id, err := uuid.Parse(body.OrderID); err == nil {
		t.OrderID = &id
	}
	if id, err := uuid.Parse(body.CardID); err == nil {
		t.CardID = &id
	}

	created, err := h.me.CreateTicket(r.Context(), t)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	h.log.Info("support ticket opened",
		slog.String("reference", created.Reference),
		slog.String("category", created.Category))

	OK(w, toTicket(created))
}

func (h *CustomerHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoSuchRow):
		Fail(w, r, NotFound, "That is not here.")
	case strings.Contains(err.Error(), "cursor is not valid"):
		FailWith(w, r, ValidationFailed, "Start the list again.",
			map[string]string{"cursor": "is not valid"})
	default:
		FailInternal(w, r, h.log, err)
	}
}

// dataLeftHere converts a balance into the real bytes it covers at one
// operator.
//
// Divided and rounded DOWN the same way internal/aaa does when it hands the
// router an allowance, so the number on the phone is the number the router
// will honour. A phone promising more than the router allows is a customer
// cut off mid-page with a screen still showing data left.
//
// nil for an unlimited card: there is no figure to show, and inventing one
// would be the only untrue thing on the screen.
func dataLeftHere(remaining *int64, weightBps int) *int64 {
	if remaining == nil {
		return nil
	}
	if weightBps <= 0 || weightBps == 10000 {
		v := *remaining
		return &v
	}
	v := *remaining * 10000 / int64(weightBps)
	return &v
}
