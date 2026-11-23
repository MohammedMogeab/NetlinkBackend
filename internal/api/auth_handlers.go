package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// AuthHandler serves everything under /v1/auth.
type AuthHandler struct {
	svc *auth.Service
	log *slog.Logger
}

func NewAuthHandler(svc *auth.Service, log *slog.Logger) *AuthHandler {
	return &AuthHandler{svc: svc, log: log}
}

func (h *AuthHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/auth/register", h.register)
	mux.HandleFunc("POST /v1/auth/login", h.login)
	mux.HandleFunc("POST /v1/auth/otp/verify", h.verifyOTP)
	mux.HandleFunc("POST /v1/auth/otp/resend", h.resendOTP)
	mux.HandleFunc("POST /v1/auth/refresh", h.refresh)
	mux.HandleFunc("POST /v1/auth/logout", h.logout)
	mux.HandleFunc("POST /v1/auth/password/forgot", h.forgotPassword)
	mux.HandleFunc("POST /v1/auth/password/reset", h.resetPassword)
}

// ─── Requests ────────────────────────────────────────────────────────────

type deviceBody struct {
	InstallationID string `json:"installationId"`
	Name           string `json:"name"`
	Platform       string `json:"platform"`
	OSVersion      string `json:"osVersion"`
	AppVersion     string `json:"appVersion"`
	PushToken      string `json:"pushToken"`
}

func (d deviceBody) toDevice() auth.Device {
	return auth.Device{
		InstallationID: d.InstallationID,
		Name:           d.Name,
		Platform:       d.Platform,
		OSVersion:      d.OSVersion,
		AppVersion:     d.AppVersion,
		PushToken:      d.PushToken,
	}
}

type registerBody struct {
	FullName     string `json:"fullName"`
	Phone        string `json:"phone"`
	Password     string `json:"password"`
	Role         string `json:"role"`
	Email        string `json:"email"`
	BusinessName string `json:"businessName"`
	City         string `json:"city"`
	Locale       string `json:"locale"`
}

type loginBody struct {
	Phone    string     `json:"phone"`
	Password string     `json:"password"`
	Device   deviceBody `json:"device"`

	// Audience names the client asking: app, console or operator. See
	// internal/auth/audience.go.
	//
	// Absent means "app", which is the weakest of the three and so the safe
	// thing for an unknown client to be given. It also means a shipped phone
	// app that has not been updated keeps working unchanged, while the
	// dashboard and the portal — which we deploy ourselves, in step with this
	// server — say what they are.
	Audience string `json:"audience"`
}

type verifyBody struct {
	ChallengeID string     `json:"challengeId"`
	Code        string     `json:"code"`
	Device      deviceBody `json:"device"`

	// Same meaning and same default as loginBody.Audience. Present because
	// this is the other endpoint that mints a session; leaving it out would
	// make OTP verification a way around the whole check.
	Audience string `json:"audience"`
}

type resendBody struct {
	ChallengeID string `json:"challengeId"`
}

type refreshBody struct {
	RefreshToken string `json:"refreshToken"`
}

type forgotBody struct {
	Phone string `json:"phone"`
}

type resetBody struct {
	ChallengeID string `json:"challengeId"`
	Code        string `json:"code"`
	NewPassword string `json:"newPassword"`
}

// ─── Handlers ────────────────────────────────────────────────────────────

func (h *AuthHandler) register(w http.ResponseWriter, r *http.Request) {
	var body registerBody
	if !decode(w, r, &body) {
		return
	}

	phone, ok := normalizePhone(body.Phone)
	if !ok {
		FailWith(w, r, ValidationFailed, "Enter a valid phone number.",
			map[string]string{"phone": "must be a valid E.164 number"})
		return
	}
	if strings.TrimSpace(body.FullName) == "" {
		FailWith(w, r, ValidationFailed, "Enter your name.",
			map[string]string{"fullName": "required"})
		return
	}

	res, err := h.svc.Register(r.Context(), auth.RegisterInput{
		FullName:     strings.TrimSpace(body.FullName),
		Phone:        phone,
		Password:     body.Password,
		Role:         body.Role,
		Email:        strings.TrimSpace(body.Email),
		BusinessName: body.BusinessName,
		City:         body.City,
		Locale:       body.Locale,
	})
	if err != nil {
		h.failAuth(w, r, err)
		return
	}

	OK(w, toChallenge(res))
}

// login returns either a session or a challenge.
//
// API.md section 3.2: the client tells them apart by whether accessToken is
// present. Today every sign-in returns a session; the challenge path is
// there for when a new device or a risk signal should require a code.
func (h *AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	var body loginBody
	if !decode(w, r, &body) {
		return
	}

	phone, ok := normalizePhone(body.Phone)
	if !ok {
		// Not a validation error on purpose. Telling the caller that a
		// number is badly formed is fine; telling them it does not exist
		// is not, and the two are easier to keep apart if sign-in has one
		// failure answer.
		Fail(w, r, InvalidCredentials, "Wrong phone number or password.")
		return
	}

	audience, ok := requestedAudience(body.Audience)
	if !ok {
		FailWith(w, r, ValidationFailed, "That client is not recognised.",
			map[string]string{"audience": "must be app, console or operator"})
		return
	}

	sess, err := h.svc.Login(r.Context(), phone, body.Password,
		body.Device.toDevice(), audience)
	if err != nil {
		h.failAuth(w, r, err)
		return
	}

	OK(w, toSession(sess))
}

// requestedAudience reads the audience a client asked for.
//
// Empty is the app, deliberately: it is the least that any of the three can
// do, so an unknown or un-updated client is given the weakest session rather
// than refused or — much worse — trusted.
//
// A non-empty value that names nothing is an error and not a silent fallback.
// Falling back would turn `"audience": "consoel"` into a customer session and
// a confusing 403 three screens later, instead of a message naming the typo.
func requestedAudience(asked string) (string, bool) {
	if asked == "" {
		return auth.AudienceApp, true
	}
	if !auth.KnownAudience(asked) {
		return "", false
	}
	return asked, true
}

func (h *AuthHandler) verifyOTP(w http.ResponseWriter, r *http.Request) {
	var body verifyBody
	if !decode(w, r, &body) {
		return
	}

	id, err := uuid.Parse(body.ChallengeID)
	if err != nil {
		Fail(w, r, ChallengeNotFound, "That code has expired. Request a new one.")
		return
	}

	audience, ok := requestedAudience(body.Audience)
	if !ok {
		FailWith(w, r, ValidationFailed, "That client is not recognised.",
			map[string]string{"audience": "must be app, console or operator"})
		return
	}

	sess, err := h.svc.VerifyOTP(r.Context(), id, body.Code,
		body.Device.toDevice(), audience)
	if err != nil {
		h.failAuth(w, r, err)
		return
	}

	OK(w, toSession(sess))
}

func (h *AuthHandler) resendOTP(w http.ResponseWriter, r *http.Request) {
	var body resendBody
	if !decode(w, r, &body) {
		return
	}

	id, err := uuid.Parse(body.ChallengeID)
	if err != nil {
		Fail(w, r, ChallengeNotFound, "That request has expired. Start again.")
		return
	}

	res, err := h.svc.ResendOTP(r.Context(), id)
	if err != nil {
		h.failAuth(w, r, err)
		return
	}

	OK(w, toChallenge(res))
}

func (h *AuthHandler) refresh(w http.ResponseWriter, r *http.Request) {
	var body refreshBody
	if !decode(w, r, &body) {
		return
	}

	sess, err := h.svc.Refresh(r.Context(), body.RefreshToken)
	if err != nil {
		if errors.Is(err, auth.ErrRefreshRejected) {
			// TOKEN_EXPIRED, not UNAUTHORIZED. API.md section 3: the app
			// refreshes once on a 401 and then clears the session. Sending
			// UNAUTHORIZED here would make it try to refresh a token that
			// has just been refused.
			Fail(w, r, TokenExpired, "Your session has ended. Please sign in.")
			return
		}
		h.failAuth(w, r, err)
		return
	}

	OK(w, tokensResponse{
		AccessToken:  sess.AccessToken,
		ExpiresIn:    sess.ExpiresIn,
		RefreshToken: sess.RefreshToken,
		TokenType:    "Bearer",
	})
}

// logout always succeeds from the client's point of view. It clears its own
// tokens regardless, so failing here would only strand it.
func (h *AuthHandler) logout(w http.ResponseWriter, r *http.Request) {
	var body refreshBody
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)

	if body.RefreshToken != "" {
		if err := h.svc.Logout(r.Context(), body.RefreshToken); err != nil {
			h.log.Warn("logout failed", "err", err)
		}
	}
	NoContent(w)
}

// forgotPassword always answers 200.
//
// API.md section 3.6. Returning PHONE_NOT_REGISTERED would let anyone work
// through Yemeni numbers and learn which hold NetLink accounts. The service
// returns a real-looking challenge for an unknown number, so the response is
// the same shape either way.
func (h *AuthHandler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var body forgotBody
	if !decode(w, r, &body) {
		return
	}

	phone, ok := normalizePhone(body.Phone)
	if !ok {
		FailWith(w, r, ValidationFailed, "Enter a valid phone number.",
			map[string]string{"phone": "must be a valid E.164 number"})
		return
	}

	res, err := h.svc.ForgotPassword(r.Context(), phone)
	if err != nil {
		h.failAuth(w, r, err)
		return
	}

	OK(w, toChallenge(res))
}

func (h *AuthHandler) resetPassword(w http.ResponseWriter, r *http.Request) {
	var body resetBody
	if !decode(w, r, &body) {
		return
	}

	id, err := uuid.Parse(body.ChallengeID)
	if err != nil {
		Fail(w, r, ChallengeNotFound, "That code has expired. Request a new one.")
		return
	}

	if err := h.svc.ResetPassword(r.Context(), id, body.Code, body.NewPassword); err != nil {
		h.failAuth(w, r, err)
		return
	}

	NoContent(w)
}

// ─── Error mapping ───────────────────────────────────────────────────────

// failAuth turns a service error into the code the app expects.
//
// One place, so a new error cannot quietly become a 500 at some call site.
func (h *AuthHandler) failAuth(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrPhoneTaken):
		Fail(w, r, PhoneAlreadyRegistered, "This number already has an account.")

	case errors.Is(err, auth.ErrBadCredentials):
		Fail(w, r, InvalidCredentials, "Wrong phone number or password.")

	case errors.Is(err, auth.ErrSuspended):
		Fail(w, r, AccountSuspended, "This account has been suspended. Contact support.")

	// The password was right; the door was wrong. Naming the right door is
	// the whole value of answering this separately — otherwise it is just a
	// politer way of saying no.
	case errors.Is(err, auth.ErrWrongAudience):
		var wrong auth.WrongAudience
		errors.As(err, &wrong)
		Fail(w, r, WrongClient, signInElsewhere(wrong.Home))

	case errors.Is(err, auth.ErrOTPWrong):
		Fail(w, r, OTPInvalid, "That code is not correct.")

	case errors.Is(err, auth.ErrOTPExpired):
		Fail(w, r, OTPExpired, "That code has expired. Request a new one.")

	case errors.Is(err, auth.ErrOTPThrottled):
		Fail(w, r, OTPThrottled, "Too many codes requested. Try again later.")

	case errors.Is(err, auth.ErrChallengeGone):
		Fail(w, r, ChallengeNotFound, "That request has expired. Start again.")

	case errors.Is(err, auth.ErrRefreshRejected):
		Fail(w, r, TokenExpired, "Your session has ended. Please sign in.")

	case errors.Is(err, auth.ErrPasswordTooShort):
		FailWith(w, r, ValidationFailed, "Use at least 8 characters.",
			map[string]string{"password": "at least 8 characters"})

	case errors.Is(err, auth.ErrPasswordCommon):
		FailWith(w, r, ValidationFailed, "That password is too easy to guess.",
			map[string]string{"password": "too common"})

	default:
		FailInternal(w, r, h.log, err)
	}
}

// signInElsewhere names the client this account belongs to.
//
// The addresses are written here and not in internal/auth because they are
// deployment facts, and because auth has no business holding strings meant to
// be read by a person.
func signInElsewhere(home string) string {
	switch home {
	case auth.AudienceConsole:
		return "This is a NetLink team account. Sign in at admin.netlinks.dev."
	case auth.AudienceOperator:
		return "This is an operator account. Sign in at netlinks.dev/operator."
	case auth.AudienceApp:
		return "This is a customer account. Sign in with the NetLink app."
	default:
		// A role in no audience at all. Nothing can be suggested, so the
		// message says only what is true.
		return "This account cannot sign in here."
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────

// decode reads a JSON body, bounded.
//
// Without MaxBytesReader a single request could hand us a gigabyte of JSON
// and take the server down.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeUpTo(w, r, v, 64<<10)
}

// decodeUpTo is decode with a different ceiling, for the handful of endpoints
// that carry an image.
//
// The ceiling has to be passed in rather than assumed, because
// MaxBytesReader fires before the handler sees the body: a request over the
// limit comes back as "The request could not be read", not as the specific
// message the handler would have given. setPhoto had exactly that problem —
// it checked for 2 MiB and told the customer "that photo is too large", and
// the check was unreachable because decode had already refused anything over
// 64 KiB with a message about nothing in particular.
func decodeUpTo(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max))
	dec.DisallowUnknownFields()

	if err := dec.Decode(v); err != nil {
		// Unknown fields are refused so a typo in the app is caught during
		// development rather than silently ignored in production.
		Fail(w, r, BadRequest, "The request could not be read.")
		return false
	}
	return true
}

var e164 = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

// normalizePhone accepts what people actually type and returns E.164.
//
//	771234567        -> +967771234567
//	0771234567       -> +967771234567
//	00967771234567   -> +967771234567
//	+967 77 123 4567 -> +967771234567
//
// The app normalises before sending, per API.md section 1.2, but a server
// that trusts the client to do that will eventually meet one that does not.
func normalizePhone(in string) (string, bool) {
	s := strings.Map(func(r rune) rune {
		if r == '+' || (r >= '0' && r <= '9') {
			return r
		}
		return -1 // drop spaces, dashes, brackets
	}, in)

	switch {
	case strings.HasPrefix(s, "+"):
		// Already international.
	case strings.HasPrefix(s, "00"):
		s = "+" + s[2:]
	case strings.HasPrefix(s, "0"):
		// A local Yemeni number with the trunk zero.
		s = "+967" + s[1:]
	case len(s) == 9 && (s[0] == '7'):
		// A bare Yemeni mobile number.
		s = "+967" + s
	default:
		return "", false
	}

	if !e164.MatchString(s) {
		return "", false
	}
	return s, true
}
