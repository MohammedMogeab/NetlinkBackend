package api

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Everything under /v1/me: the account, its devices, its history, its bell.
//
// ─── Why this file exists at all ─────────────────────────────────────────
//
// The phone app calls eleven routes under this prefix and until now none of
// them existed. The worst consequence was not a missing screen but a missing
// session: src/shared/data/useAuth.ts restores a sign-in by calling GET /me,
// and its catch calls signOut(). A 404 therefore signed the customer out every
// single time they opened the app, and nothing else in the app restores a
// session. One route that reads one row fixes that.
//
// ─── The rule every handler here keeps ───────────────────────────────────
//
// The user id comes from the token and from nowhere else. No handler in this
// file reads an id from the path, the query or the body — the same rule
// operator_handlers.go keeps, and for the same reason. The path ids that do
// appear (a device, a notification, a transaction) are the id OF the thing,
// and every query that takes one is also scoped by the caller.

type MeHandler struct {
	me  *store.Me
	svc *auth.Service
	log *slog.Logger
}

func NewMeHandler(me *store.Me, svc *auth.Service, log *slog.Logger) *MeHandler {
	return &MeHandler{me: me, svc: svc, log: log}
}

func (h *MeHandler) Register(mux *http.ServeMux, verifier Verifier) {
	authed := Authenticated(verifier)

	// An app token, like the rest of the customer surface. A dashboard token
	// has no profile screen to serve and no business holding one.
	app := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceApp)(next))
	}

	mux.Handle("GET /v1/me", app(http.HandlerFunc(h.profile)))
	mux.Handle("PATCH /v1/me", app(http.HandlerFunc(h.update)))
	mux.Handle("POST /v1/me/deletion-request", app(http.HandlerFunc(h.requestDeletion)))

	mux.Handle("PUT /v1/me/photo", app(http.HandlerFunc(h.setPhoto)))
	mux.Handle("DELETE /v1/me/photo", app(http.HandlerFunc(h.deletePhoto)))

	mux.Handle("GET /v1/me/devices", app(http.HandlerFunc(h.devices)))

	// Registered after sign-in rather than during it. Getting a push token
	// means asking for notification permission, and a system prompt before
	// the customer knows what the app is, is the prompt people refuse — on
	// Android 13 and later, close to permanently.
	mux.Handle("PUT /v1/me/push-token", app(http.HandlerFunc(h.setPushToken)))
	mux.Handle("DELETE /v1/me/devices/{id}", app(http.HandlerFunc(h.signOutDevice)))

	// read-all before {id}/read is not required — Go's ServeMux prefers the
	// more specific pattern — but the two are listed together so a reader can
	// see that both exist. The literal-versus-wildcard trap that bit
	// /v1/packages/quote does not apply here: these differ in their last
	// segment, not in a segment a wildcard could swallow.
	mux.Handle("GET /v1/me/notifications", app(http.HandlerFunc(h.notifications)))
	mux.Handle("GET /v1/me/notifications/unread-count", app(http.HandlerFunc(h.unreadCount)))
	mux.Handle("POST /v1/me/notifications/read-all", app(http.HandlerFunc(h.markAllRead)))
	mux.Handle("POST /v1/me/notifications/{id}/read", app(http.HandlerFunc(h.markRead)))

	mux.Handle("GET /v1/me/transactions", app(http.HandlerFunc(h.transactions)))
	mux.Handle("GET /v1/me/transactions/{id}", app(http.HandlerFunc(h.transaction)))

	// Changing a password is an auth operation, but it is reached from the
	// account screen and needs a signed-in caller, so it is wired here rather
	// than in auth_handlers.go where every other route is anonymous.
	mux.Handle("POST /v1/auth/password/change", app(http.HandlerFunc(h.changePassword)))
}

// ─── The profile ─────────────────────────────────────────────────────────

func (h *MeHandler) profile(w http.ResponseWriter, r *http.Request) {
	p, err := h.me.Profile(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toProfile(p))
}

type updateProfileRequest struct {
	FullName     *string `json:"fullName"`
	Email        *string `json:"email"`
	Locale       *string `json:"locale"`
	BusinessName *string `json:"businessName"`
	City         *string `json:"city"`

	// Pointers, like the rest. A plain bool would make every PATCH that did
	// not mention alerts turn all three off — and the screen that sends the
	// most PATCHes is the one that edits a name.
	Alerts *struct {
		LowBalance *bool `json:"lowBalance"`
		Expiry     *bool `json:"expiry"`
		Promotions *bool `json:"promotions"`
	} `json:"alerts"`
}

func (h *MeHandler) update(w http.ResponseWriter, r *http.Request) {
	var body updateProfileRequest
	if !decode(w, r, &body) {
		return
	}

	// Trimmed, because a name typed on a phone keyboard collects spaces and
	// " Ahmed " and "Ahmed" are the same person. Validated after trimming, so
	// a field of spaces is caught rather than stored.
	fields := map[string]string{}
	if body.FullName != nil {
		*body.FullName = strings.TrimSpace(*body.FullName)
		if *body.FullName == "" {
			fields["fullName"] = "cannot be empty"
		} else if len(*body.FullName) > 120 {
			fields["fullName"] = "is too long"
		}
	}
	if body.Email != nil {
		*body.Email = strings.TrimSpace(*body.Email)
		// Deliberately barely a check. An address is proved by sending to it,
		// not by a regular expression, and every clever email pattern rejects
		// somebody's real address. This only catches a typed mistake.
		if *body.Email != "" && (!strings.Contains(*body.Email, "@") || len(*body.Email) > 254) {
			fields["email"] = "is not a valid email address"
		}
	}
	if body.Locale != nil && *body.Locale != "ar" && *body.Locale != "en" {
		fields["locale"] = "must be ar or en"
	}
	if len(fields) > 0 {
		FailWith(w, r, ValidationFailed, "Please check what you entered.", fields)
		return
	}

	patch := store.ProfilePatch{
		FullName:     body.FullName,
		Email:        body.Email,
		Locale:       body.Locale,
		BusinessName: body.BusinessName,
		City:         body.City,
	}
	if body.Alerts != nil {
		patch.AlertLowBalance = body.Alerts.LowBalance
		patch.AlertExpiry = body.Alerts.Expiry
		patch.AlertPromotions = body.Alerts.Promotions
	}

	p, err := h.me.UpdateProfile(r.Context(), UserIDOf(r.Context()), patch)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toProfile(p))
}

type pushTokenRequest struct {
	// Which phone. The app's own installation id, the same one it sends at
	// sign-in — a token belongs to one handset, and writing it against the
	// wrong row would send this customer's warnings to somebody else's phone.
	InstallationID string `json:"installationId"`

	// Empty turns push off for this device, which is how the app reports a
	// customer revoking notification permission in their phone settings.
	Token string `json:"token"`
}

func (h *MeHandler) setPushToken(w http.ResponseWriter, r *http.Request) {
	var body pushTokenRequest
	if !decode(w, r, &body) {
		return
	}

	if strings.TrimSpace(body.InstallationID) == "" {
		FailWith(w, r, ValidationFailed, "Which device is this?",
			map[string]string{"installationId": "is required"})
		return
	}

	// Shape-checked, not validated against the service. An Expo token looks
	// like ExponentPushToken[...]; anything else is either a mistake or an
	// attempt to have us send somewhere else, and both are worth refusing
	// before the value reaches the queue.
	token := strings.TrimSpace(body.Token)
	if token != "" && !strings.HasPrefix(token, "ExponentPushToken[") {
		FailWith(w, r, ValidationFailed, "That is not a push token.",
			map[string]string{"token": "is not valid"})
		return
	}

	if err := h.me.SetPushToken(r.Context(), UserIDOf(r.Context()),
		strings.TrimSpace(body.InstallationID), token); err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, map[string]any{"ok": true})
}

// ─── Deleting the account ────────────────────────────────────────────────

// requestDeletion opens the 30-day window.
//
// Google Play requires an in-app route to deletion, and netlinks.dev/delete-account
// is the web half of the same requirement. This is the half that actually does
// something.
//
// Every session is ended as part of it. A customer who has just asked to
// delete their account and is then still signed in on another phone has been
// told something untrue.
func (h *MeHandler) requestDeletion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := UserIDOf(ctx)

	when, err := h.me.RequestDeletion(ctx, userID, time.Now())
	if err != nil {
		h.fail(w, r, err)
		return
	}

	if err := h.me.RevokeEverySession(ctx, userID, "deletion_requested"); err != nil {
		// The window is open, which is the part that matters and the part the
		// customer was promised. A session that outlives it by fifteen minutes
		// is worth a log line, not a failed request that would make them tap
		// the button again.
		h.log.Warn("could not end sessions after a deletion request",
			slog.String("user", userID.String()), "err", err)
	}

	h.log.Info("account deletion requested",
		slog.String("user", userID.String()),
		slog.Time("scheduled_for", when))

	OK(w, map[string]string{"scheduledFor": when.UTC().Format(time.RFC3339)})
}

// ─── Devices ─────────────────────────────────────────────────────────────

type deviceResponse struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Platform     string `json:"platform"`
	LastActiveAt string `json:"lastActiveAt"`
	IsCurrent    bool   `json:"isCurrent"`
}

func (h *MeHandler) devices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	list, err := h.me.Devices(ctx, UserIDOf(ctx))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	// Which row is the phone asking. It comes off the token rather than being
	// inferred from last_active_at, because the app hides the sign-out button
	// on the current device and guessing wrong offers somebody a button that
	// logs them out of the screen they are looking at.
	current := DeviceIDOf(ctx)

	out := make([]deviceResponse, 0, len(list))
	for _, d := range list {
		out = append(out, deviceResponse{
			ID:           d.ID.String(),
			Name:         deviceName(d),
			Platform:     platformOf(d.Platform),
			LastActiveAt: d.LastActiveAt.UTC().Format(time.RFC3339),
			IsCurrent:    current != "" && current == d.ID.String(),
		})
	}
	OK(w, out)
}

func (h *MeHandler) signOutDevice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "That device is not on this account.")
		return
	}

	ctx := r.Context()

	// Signing out the device you are holding is allowed — it is just a logout
	// — but the app hides the button, so reaching here with your own id is
	// either a stale list or somebody poking. Either way it does what it says.
	if err := h.me.SignOutDevice(ctx, UserIDOf(ctx), id); err != nil {
		h.fail(w, r, err)
		return
	}
	NoContent(w)
}

// deviceName is what the list shows when the app never sent one.
//
// A row with an empty name renders as a blank line with a sign-out button
// next to it, which is worse than a generic label.
func deviceName(d store.Device) string {
	if d.Name != "" {
		return d.Name
	}
	switch platformOf(d.Platform) {
	case "ios":
		return "iPhone"
	case "android":
		return "Android phone"
	default:
		return "Unknown device"
	}
}

// platformOf narrows whatever the client sent to the three the app's type
// allows. An unrecognised value renders as no icon, so it becomes "web",
// which is the app's own fallback shape.
func platformOf(s string) string {
	switch strings.ToLower(s) {
	case "ios":
		return "ios"
	case "android":
		return "android"
	default:
		return "web"
	}
}

// ─── Notifications ───────────────────────────────────────────────────────

type notificationResponse struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Read      bool   `json:"read"`
	DeepLink  string `json:"deepLink,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func (h *MeHandler) notifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	list, next, err := h.me.Notifications(ctx, UserIDOf(ctx), localeOf(r),
		r.URL.Query().Get("cursor"), limitOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := make([]notificationResponse, 0, len(list))
	for _, n := range list {
		out = append(out, notificationResponse{
			ID:        n.ID.String(),
			Type:      n.Type,
			Title:     n.Title,
			Body:      n.Body,
			Read:      n.Read,
			DeepLink:  n.DeepLink,
			CreatedAt: n.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	OK(w, page[notificationResponse]{Items: out, NextCursor: next})
}

func (h *MeHandler) unreadCount(w http.ResponseWriter, r *http.Request) {
	n, err := h.me.UnreadCount(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, map[string]int{"count": n})
}

func (h *MeHandler) markRead(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "That notification does not exist.")
		return
	}
	if err := h.me.MarkRead(r.Context(), UserIDOf(r.Context()), id); err != nil {
		h.fail(w, r, err)
		return
	}
	NoContent(w)
}

func (h *MeHandler) markAllRead(w http.ResponseWriter, r *http.Request) {
	if err := h.me.MarkAllRead(r.Context(), UserIDOf(r.Context())); err != nil {
		h.fail(w, r, err)
		return
	}
	NoContent(w)
}

// ─── Transactions ────────────────────────────────────────────────────────

// moneyResponse is gone. It used to be:
//
//	type moneyResponse struct {
//	    Minor    int64  `json:"minor"`
//	    Currency string `json:"currency"`
//	}
//
// Two structs described one idea. `money` in card_handlers.go sends
// {"amount": 150000}, this one sent {"minor": 150000}, and both were
// labelled "amount" by the field that held them. The app reads
// money.amount, so package prices rendered and transaction amounts came
// out as
//
//	NaN YER
//
// on every row — because Math.round(undefined / 100) is NaN and nothing in
// TypeScript objects to reading a field the type promised was there.
//
// One shape now, everywhere the app reads. The operator portal has its own
// moneyJSON with `minor`: a different consumer that is self-consistent, and
// changing it buys nothing today.

type transactionResponse struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Amount    money  `json:"amount"`
	Status    string `json:"status"`
	OrderID   string `json:"orderId,omitempty"`
	CardID    string `json:"cardId,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func toTransaction(t store.Transaction) transactionResponse {
	out := transactionResponse{
		ID:        t.ID.String(),
		Type:      t.Type,
		Title:     t.Title,
		Subtitle:  t.Subtitle,
		Amount:    money{Amount: t.AmountMinor, Currency: t.Currency},
		Status:    t.Status,
		OrderID:   t.OrderID.String(),
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
	}
	if t.CardID != nil {
		out.CardID = t.CardID.String()
	}
	return out
}

func (h *MeHandler) transactions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	list, next, err := h.me.Transactions(ctx, UserIDOf(ctx), localeOf(r),
		r.URL.Query().Get("cursor"), limitOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := make([]transactionResponse, 0, len(list))
	for _, t := range list {
		out = append(out, toTransaction(t))
	}
	OK(w, page[transactionResponse]{Items: out, NextCursor: next})
}

func (h *MeHandler) transaction(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "That transaction does not exist.")
		return
	}

	t, err := h.me.Transaction(r.Context(), UserIDOf(r.Context()), id, localeOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toTransaction(t))
}

// ─── Changing a password ─────────────────────────────────────────────────

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// changePassword needs the current one, and ends every other session.
//
// The current password is required even though the caller already holds a
// valid token: a phone left unlocked on a table is exactly the situation where
// somebody changes the password and takes the account. Knowing the old one is
// the only thing that distinguishes the owner from whoever picked it up.
//
// Every other session ends because a password change is what somebody does
// when they think they have been compromised, and leaving the intruder's
// session alive makes the whole gesture pointless. The caller's own session
// survives, so they are not signed out of the screen they just used.
func (h *MeHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	var body changePasswordRequest
	if !decode(w, r, &body) {
		return
	}

	ctx := r.Context()
	err := h.svc.ChangePassword(ctx, UserIDOf(ctx), body.CurrentPassword, body.NewPassword)
	switch {
	case err == nil:
		NoContent(w)

	case errors.Is(err, auth.ErrBadCredentials):
		// Not VALIDATION_FAILED: the app shows this under the current-password
		// field, and it is the same answer sign-in gives for the same mistake.
		Fail(w, r, InvalidCredentials, "That is not your current password.")

	case errors.Is(err, auth.ErrPasswordTooShort):
		FailWith(w, r, ValidationFailed, "Use at least 8 characters.",
			map[string]string{"newPassword": "at least 8 characters"})

	case errors.Is(err, auth.ErrPasswordCommon):
		FailWith(w, r, ValidationFailed, "That password is too easy to guess.",
			map[string]string{"newPassword": "too common"})

	default:
		h.fail(w, r, err)
	}
}

// ─── The profile photo ───────────────────────────────────────────────────

// photoRequest is base64 in JSON, not raw bytes and not multipart.
//
// Raw bytes would be smaller — about 6 kB rather than 8 — and that was the
// first design. It was wrong: the app's HTTP client sets Content-Type to
// application/json for every request it makes, so a binary body would have
// meant a second request path in the app, with its own copy of the
// Authorization header, the refresh-on-401 dance and the retry policy.
//
// Two kilobytes is a worse thing to save than a duplicated auth path is to
// avoid. Base64 costs a third more on the wire and nothing in complexity.
type photoRequest struct {
	// Bare base64, no data: prefix. The app has the bytes from
	// expo-image-manipulator in exactly this form.
	Photo string `json:"photo"`
}

// setPhoto stores a new avatar.
//
// There is no check on what the client says the image is. A client that lies
// is not stopped by being asked, and one that tells the truth is not needed:
// reencodeAvatar decides by decoding, which is the only answer that cannot be
// talked out of.
func (h *MeHandler) setPhoto(w http.ResponseWriter, r *http.Request) {
	userID := UserIDOf(r.Context())

	// A little over the base64 of maxAvatarUpload, so the specific message
	// below is the one a too-large photo gets.
	var body photoRequest
	if !decodeUpTo(w, r, &body, maxAvatarUpload*4/3+4<<10) {
		return
	}

	// Length-checked before decoding, so an enormous string is refused
	// without allocating its decoded form first. Base64 is four bytes out per
	// three in, hence the ratio.
	if len(body.Photo) == 0 || len(body.Photo) > maxAvatarUpload*4/3 {
		FailWith(w, r, ValidationFailed, "That photo is too large.",
			map[string]string{"photo": "must be smaller than 2 MB"})
		return
	}

	raw, err := base64.StdEncoding.DecodeString(body.Photo)
	if err != nil {
		FailWith(w, r, ValidationFailed, "That file is not an image we can use.",
			map[string]string{"photo": "must be base64"})
		return
	}

	jpegBytes, err := reencodeAvatar(raw)
	switch {
	case errors.Is(err, errAvatarTooLarge):
		FailWith(w, r, ValidationFailed, "That photo is too big.",
			map[string]string{"photo": "must be at most 512 by 512"})
		return
	case err != nil:
		// One message for "not an image" and "we could not re-encode it".
		// The customer's next action is the same either way: choose another
		// photo. Telling the two apart would only help somebody probing the
		// decoder.
		FailWith(w, r, ValidationFailed, "That file is not an image we can use.",
			map[string]string{"photo": "must be a JPEG or PNG"})
		return
	}

	if err := h.me.SetAvatar(r.Context(), userID, jpegBytes); err != nil {
		h.fail(w, r, err)
		return
	}

	// The profile back, so the app re-renders from one answer instead of
	// patching its own cache and hoping the two agree.
	p, err := h.me.Profile(r.Context(), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toProfile(p))
}

// deletePhoto removes it. Deleting one that is not there succeeds: the caller
// asked for an account with no photo, and that is the state they get.
func (h *MeHandler) deletePhoto(w http.ResponseWriter, r *http.Request) {
	userID := UserIDOf(r.Context())

	if err := h.me.DeleteAvatar(r.Context(), userID); err != nil {
		h.fail(w, r, err)
		return
	}

	p, err := h.me.Profile(r.Context(), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toProfile(p))
}

// ─── Shared ──────────────────────────────────────────────────────────────

func toProfile(p store.Profile) userResponse {
	return userResponse{
		ID:           p.ID.String(),
		FullName:     p.FullName,
		Phone:        p.Phone,
		Email:        p.Email,
		Role:         p.Role,
		Locale:       p.Locale,
		Region:       p.Region,
		BusinessName: p.BusinessName,
		City:         p.City,
		AvatarURL:    avatarDataURI(p.Avatar),
		CreatedAt:    p.CreatedAt.UTC().Format(time.RFC3339),
		Alerts: alertsResponse{
			LowBalance: p.AlertLowBalance,
			Expiry:     p.AlertExpiry,
			Promotions: p.AlertPromotions,
		},
	}
}

func limitOf(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		return 0 // the store clamps this to its default
	}
	return n
}

func (h *MeHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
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
