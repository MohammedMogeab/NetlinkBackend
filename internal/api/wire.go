package api

import (
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// The shapes on the wire, exactly as API.md section 13 defines them.
//
// JSON is camelCase because the app already expects it. The database is
// snake_case, so this is where the two meet — API.md section 1.2 says not to
// leak column names onto the wire, and this file is how that is kept true.
//
// Timestamps are RFC 3339 in UTC with a Z, always. Sending a local offset
// would be read by the app as a different instant.

type tokensResponse struct {
	AccessToken  string `json:"accessToken"`
	ExpiresIn    int    `json:"expiresIn"`
	RefreshToken string `json:"refreshToken"`
	TokenType    string `json:"tokenType"`
}

type userResponse struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	Phone    string `json:"phone"`
	Email    string `json:"email,omitempty"`
	Role     string `json:"role"`
	Locale   string `json:"locale"`
	Region   string `json:"region,omitempty"`

	// Supplier only, and omitted for everybody else. The app reads both on
	// ApiUser and edits them through UpdateProfileRequest; they had nowhere
	// to live until migration 0022, so registration silently discarded them.
	BusinessName string `json:"businessName,omitempty"`
	City         string `json:"city,omitempty"`

	// The profile photo, inline, as a data URI.
	//
	// contract.ts has declared avatarUrl?: string since before there was
	// anywhere to store one. A data URI is a valid value for it, and
	// expo-image renders it, so the app needs no new field and no new
	// request: the photo arrives with the profile it belongs to.
	//
	// About six kilobytes. omitempty, so an account with no photo sends
	// nothing rather than an empty string the app would have to test for.
	AvatarURL string `json:"avatarUrl,omitempty"`

	// What the customer asked to be told about.
	//
	// Not omitempty: false is the meaningful value here, and omitting it would
	// make "turned off" indistinguishable from "this build of the server does
	// not know about alerts" — which the app would then render as on.
	Alerts alertsResponse `json:"alerts"`

	CreatedAt string `json:"createdAt"`
}

// alertsResponse is what the Settings screen renders and writes back.
//
// On the user rather than on a settings route of its own, because the app
// reads the profile on every cold start anyway. A second round trip to learn
// three booleans is a second thing that can fail on a bad connection, in an
// app whose customers are frequently on no connection at all.
type alertsResponse struct {
	LowBalance bool `json:"lowBalance"`
	Expiry     bool `json:"expiry"`
	Promotions bool `json:"promotions"`
}

// sessionResponse is AuthSession: the tokens, plus the user.
//
// Inline rather than nested, because API.md defines it as
// `AuthTokens & { user: User }`.
type sessionResponse struct {
	tokensResponse
	User userResponse `json:"user"`
}

type challengeResponse struct {
	ChallengeID       string `json:"challengeId"`
	MaskedPhone       string `json:"maskedPhone"`
	ExpiresAt         string `json:"expiresAt"`
	AttemptsRemaining int    `json:"attemptsRemaining"`
	ResendAfter       int    `json:"resendAfter"`
}

func toUser(u auth.User) userResponse {
	return userResponse{
		ID:        u.ID.String(),
		FullName:  u.FullName,
		Phone:     u.Phone,
		Email:     u.Email,
		Role:      u.Role,
		Locale:    u.Locale,
		Region:    u.Region,
		CreatedAt: rfc3339(u.CreatedAt),
	}
}

func toSession(s auth.Session) sessionResponse {
	return sessionResponse{
		tokensResponse: tokensResponse{
			AccessToken:  s.AccessToken,
			ExpiresIn:    s.ExpiresIn,
			RefreshToken: s.RefreshToken,
			TokenType:    "Bearer",
		},
		User: toUser(s.User),
	}
}

func toChallenge(c auth.ChallengeResult) challengeResponse {
	return challengeResponse{
		ChallengeID:       c.ChallengeID.String(),
		MaskedPhone:       c.MaskedPhone,
		ExpiresAt:         rfc3339(c.ExpiresAt),
		AttemptsRemaining: c.AttemptsRemaining,
		ResendAfter:       c.ResendAfter,
	}
}

// rfc3339 formats in UTC with a Z, per API.md section 1.2.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
