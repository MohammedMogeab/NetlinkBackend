// Package api is the HTTP surface the mobile app talks to.
//
// API.md is the contract and the app is already built against it. Our job is
// to answer it correctly, not to change it. Where this package and API.md
// disagree, API.md wins.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// Code is the machine-readable error code from API.md section 1.4.
//
// The client branches on this and never reads the message. Adding a code is
// a breaking change for the app's error handling, so they are enumerated
// here rather than written inline at each call site.
type Code string

const (
	BadRequest         Code = "BAD_REQUEST"
	ValidationFailed   Code = "VALIDATION_FAILED"
	Unauthorized       Code = "UNAUTHORIZED"
	TokenExpired       Code = "TOKEN_EXPIRED"
	Forbidden          Code = "FORBIDDEN"
	NotFound           Code = "NOT_FOUND"
	Conflict           Code = "CONFLICT"
	RateLimited        Code = "RATE_LIMITED"
	Internal           Code = "INTERNAL"
	ServiceUnavailable Code = "SERVICE_UNAVAILABLE"
	UpgradeRequired    Code = "UPGRADE_REQUIRED"

	InvalidCredentials     Code = "INVALID_CREDENTIALS"
	PhoneAlreadyRegistered Code = "PHONE_ALREADY_REGISTERED"
	OTPInvalid             Code = "OTP_INVALID"
	OTPExpired             Code = "OTP_EXPIRED"
	OTPThrottled           Code = "OTP_THROTTLED"
	ChallengeNotFound      Code = "CHALLENGE_NOT_FOUND"
	AccountSuspended       Code = "ACCOUNT_SUSPENDED"

	// WrongClient is a correct password at the wrong front door — a team
	// account in the phone app, a customer at the dashboard. Distinct from
	// INVALID_CREDENTIALS on purpose: the password was right, and saying
	// otherwise sends somebody to reset a password that works, which costs an
	// SMS and still does not let them in. See internal/auth/audience.go.
	WrongClient Code = "WRONG_CLIENT"

	PackageUnavailable Code = "PACKAGE_UNAVAILABLE"
	QuoteExpired       Code = "QUOTE_EXPIRED"
	CodeTaken          Code = "CODE_TAKEN"
	CodeInvalid        Code = "CODE_INVALID"

	PaymentMethodUnavailable Code = "PAYMENT_METHOD_UNAVAILABLE"
	PaymentDeclined          Code = "PAYMENT_DECLINED"
	PaymentTimeout           Code = "PAYMENT_TIMEOUT"
	InsufficientBalance      Code = "INSUFFICIENT_BALANCE"
	OrderNotFulfillable      Code = "ORDER_NOT_FULFILLABLE"

	CardNotFound Code = "CARD_NOT_FOUND"
	CardExpired  Code = "CARD_EXPIRED"
	CardDisabled Code = "CARD_DISABLED"

	InsufficientWalletBalance Code = "INSUFFICIENT_WALLET_BALANCE"
	InsufficientInventory     Code = "INSUFFICIENT_INVENTORY"
	DistributionFailed        Code = "DISTRIBUTION_FAILED"
	RecipientUnreachable      Code = "RECIPIENT_UNREACHABLE"
)

// status is the HTTP status each code must be sent with.
//
// A table rather than a decision at each call site, because the app branches
// on the pair. PHONE_ALREADY_REGISTERED arriving as 400 instead of 409 would
// send the customer down the wrong path in the app.
var status = map[Code]int{
	BadRequest:         http.StatusBadRequest,
	ValidationFailed:   http.StatusUnprocessableEntity,
	Unauthorized:       http.StatusUnauthorized,
	TokenExpired:       http.StatusUnauthorized,
	Forbidden:          http.StatusForbidden,
	NotFound:           http.StatusNotFound,
	Conflict:           http.StatusConflict,
	RateLimited:        http.StatusTooManyRequests,
	Internal:           http.StatusInternalServerError,
	ServiceUnavailable: http.StatusServiceUnavailable,
	UpgradeRequired:    http.StatusUpgradeRequired,

	InvalidCredentials:     http.StatusUnauthorized,
	PhoneAlreadyRegistered: http.StatusConflict,
	OTPInvalid:             http.StatusUnauthorized,
	OTPExpired:             http.StatusGone,
	OTPThrottled:           http.StatusTooManyRequests,
	ChallengeNotFound:      http.StatusNotFound,
	AccountSuspended:       http.StatusForbidden,
	WrongClient:            http.StatusForbidden,

	PackageUnavailable: http.StatusNotFound,
	QuoteExpired:       http.StatusGone,
	CodeTaken:          http.StatusConflict,
	CodeInvalid:        http.StatusUnprocessableEntity,

	PaymentMethodUnavailable: http.StatusUnprocessableEntity,
	PaymentDeclined:          http.StatusPaymentRequired,
	PaymentTimeout:           http.StatusRequestTimeout,
	InsufficientBalance:      http.StatusPaymentRequired,
	OrderNotFulfillable:      http.StatusConflict,

	CardNotFound: http.StatusNotFound,
	CardExpired:  http.StatusConflict,
	CardDisabled: http.StatusConflict,

	InsufficientWalletBalance: http.StatusPaymentRequired,
	InsufficientInventory:     http.StatusConflict,
	DistributionFailed:        http.StatusBadGateway,
	RecipientUnreachable:      http.StatusUnprocessableEntity,
}

// Status returns the HTTP status for a code, or 500 for one we do not know.
func Status(c Code) int {
	if s, ok := status[c]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// Error is the only body a non-2xx response ever has. API.md section 1.4.
type Error struct {
	Err struct {
		Code       Code              `json:"code"`
		Message    string            `json:"message"`
		Details    map[string]string `json:"details,omitempty"`
		RequestID  string            `json:"requestId,omitempty"`
		RetryAfter int               `json:"retryAfter,omitempty"`
	} `json:"error"`
}

// Fail is how every handler reports a failure.
//
// message is human-facing and localised. The app usually replaces it with
// its own string, but support staff read it in logs, so it should say
// something useful rather than repeating the code.
func Fail(w http.ResponseWriter, r *http.Request, c Code, message string) {
	FailWith(w, r, c, message, nil)
}

// FailWith adds field-level detail, keyed by request field.
func FailWith(w http.ResponseWriter, r *http.Request, c Code, message string,
	details map[string]string) {

	var body Error
	body.Err.Code = c
	body.Err.Message = message
	body.Err.Details = details
	body.Err.RequestID = RequestIDOf(r.Context())

	if c == RateLimited || c == ServiceUnavailable {
		// API.md lists Retry-After on both. A client that retries
		// immediately on a 429 makes the situation worse.
		if body.Err.RetryAfter == 0 {
			body.Err.RetryAfter = 5
		}
		w.Header().Set("Retry-After", "5")
	}

	writeJSON(w, Status(c), body)
}

// FailInternal reports a fault without telling the caller anything about it.
//
// The error goes to the log with the request id; the client gets only the
// code. An internal message can carry a database error, a file path, or a
// query — none of which belong in a response to a phone.
func FailInternal(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	log.Error("request failed",
		slog.String("request_id", RequestIDOf(r.Context())),
		slog.String("path", r.URL.Path),
		slog.Any("err", err))

	Fail(w, r, Internal, "Something went wrong. Please try again.")
}

// OK writes a successful JSON response.
func OK(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

// Created writes a 201.
func Created(w http.ResponseWriter, v any) { writeJSON(w, http.StatusCreated, v) }

// NoContent writes a 204.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
