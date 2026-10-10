package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxUserID
	ctxRole
	ctxAudience
	ctxDeviceID
)

// ─── Request id ──────────────────────────────────────────────────────────

// RequestID carries a client-supplied X-Request-Id through the request, and
// makes one up when the client did not send one.
//
// API.md section 1.3 says to log it and echo it in error bodies. It is what
// lets a support agent take the id from a customer's screen and find the
// exact request in the log.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")

		// Do not trust the client's value into a log line unbounded.
		if len(id) > 64 || !printable(id) {
			id = ""
		}
		if id == "" {
			id = newID()
		}

		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(
			context.WithValue(r.Context(), ctxRequestID, id)))
	})
}

func RequestIDOf(ctx context.Context) string {
	s, _ := ctx.Value(ctxRequestID).(string)
	return s
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

// ─── Logging ─────────────────────────────────────────────────────────────

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Logging records one line per request.
//
// It deliberately does not log the body, the query string, or the
// Authorization header. Those carry codes, tokens and phone numbers, and
// API.md section 12.8 says none of them may ever reach a log.
func Logging(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w}

			next.ServeHTTP(sw, r)

			log.Info("request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", sw.status),
				slog.Duration("took", time.Since(start)),
				slog.String("request_id", RequestIDOf(r.Context())))
		})
	}
}

// ─── Recovery ────────────────────────────────────────────────────────────

// Recover turns a panic into a 500 instead of killing the whole server.
//
// One bad request must not take the platform down for everyone.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					log.Error("panic",
						slog.Any("value", v),
						slog.String("path", r.URL.Path),
						slog.String("request_id", RequestIDOf(r.Context())))

					Fail(w, r, Internal, "Something went wrong. Please try again.")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// ─── Authentication ──────────────────────────────────────────────────────

// Verifier checks an access token. The real one lives in internal/auth.
type Verifier interface {
	Verify(token string) (userID uuid.UUID, role, audience, deviceID string, err error)
}

// ErrTokenExpired lets the middleware answer TOKEN_EXPIRED rather than
// UNAUTHORIZED, which is what tells the app to refresh and retry once
// instead of sending the customer back to the sign-in screen.
type ErrTokenExpired struct{ Err error }

func (e ErrTokenExpired) Error() string { return "token expired" }
func (e ErrTokenExpired) Unwrap() error { return e.Err }

// Authenticated rejects anything without a valid access token.
func Authenticated(v Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearer(r)
			if raw == "" {
				Fail(w, r, Unauthorized, "Please sign in.")
				return
			}

			userID, role, audience, deviceID, err := v.Verify(raw)
			if err != nil {
				var expired ErrTokenExpired
				if asErr(err, &expired) {
					Fail(w, r, TokenExpired, "Your session expired.")
					return
				}
				Fail(w, r, Unauthorized, "Please sign in.")
				return
			}

			next.ServeHTTP(w, r.WithContext(
				withUser(r.Context(), userID, role, audience, deviceID)))
		})
	}
}

// withUser puts the caller's identity on the context.
func withUser(ctx context.Context, userID uuid.UUID, role, audience, deviceID string) context.Context {
	ctx = context.WithValue(ctx, ctxUserID, userID)
	ctx = context.WithValue(ctx, ctxAudience, audience)
	ctx = context.WithValue(ctx, ctxDeviceID, deviceID)
	return context.WithValue(ctx, ctxRole, role)
}

// RequireRole refuses a customer token on a supplier route.
//
// This is route-level only. It is not a substitute for checking that the
// object being read belongs to the caller — API.md section 12.5. Returning
// another customer's card is handing a stranger a working voucher.
func RequireRole(role string) func(http.Handler) http.Handler {
	return RequireAnyRole(role)
}

// RequireAnyRole allows a token carrying any one of the roles listed.
//
// Deliberately a list and not a hierarchy. "admin implies staff" reads as
// obvious and then the one place it is not — an admin-only route that staff
// must never reach — is the place somebody relies on the implication. Listing
// both roles at every route is two more words and no inference to get wrong.
//
// Called with no roles it refuses everything. A route that lost its role list
// to a bad edit must close, not open.
func RequireAnyRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// With no token at all RoleOf returns "", which matches nothing
			// here, so this fails closed even if Authenticated was forgotten.
			// That is a weaker guarantee than running Authenticated and should
			// not be relied on — but it is the safe direction to fail in.
			got := RoleOf(r.Context())
			for _, want := range roles {
				if got == want && got != "" {
					next.ServeHTTP(w, r)
					return
				}
			}
			Fail(w, r, Forbidden, "This account cannot do that.")
		})
	}
}

// RequireAudience refuses a token minted for a different client.
//
// RequireAnyRole asks who you are. This asks where your token came from, and
// the two are not the same question. A staff member signing into the phone app
// is still staff — the role check waves them through — but the token now
// sitting on that phone must not reach /v1/admin/, because that route hands
// back RADIUS secrets in the clear and a phone is a thing people lose.
//
// The audience is fixed at sign-in and carried through every refresh, so this
// cannot be worked around by waiting. See internal/auth/audience.go.
//
// Fails closed on an empty list and on an empty audience, for the reason
// RequireAnyRole does: a route that loses its list to a bad edit must shut.
func RequireAudience(audiences ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := AudienceOf(r.Context())
			for _, want := range audiences {
				if got == want && got != "" {
					next.ServeHTTP(w, r)
					return
				}
			}
			// Deliberately the same wording as the role refusal. Somebody
			// probing with a stolen phone learns that the door is shut, not
			// which of the two locks stopped them.
			Fail(w, r, Forbidden, "This account cannot do that.")
		})
	}
}

func UserIDOf(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(ctxUserID).(uuid.UUID)
	return id
}

func RoleOf(ctx context.Context) string {
	s, _ := ctx.Value(ctxRole).(string)
	return s
}

// AudienceOf returns which client the caller's token was minted for.
func AudienceOf(ctx context.Context) string {
	s, _ := ctx.Value(ctxAudience).(string)
	return s
}

// DeviceIDOf returns the installation this session was opened on, or "" when
// the client sent no device. Only /me/devices reads it, to mark the row
// belonging to the phone that is asking.
func DeviceIDOf(ctx context.Context) string {
	s, _ := ctx.Value(ctxDeviceID).(string)
	return s
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// asErr is errors.As without importing errors into every file here.
func asErr[T error](err error, target *T) bool {
	for err != nil {
		if v, ok := err.(T); ok {
			*target = v
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// ─── Chain ───────────────────────────────────────────────────────────────

// Chain applies middleware in the order given, so the first listed is the
// outermost and sees the request first.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
