package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// What POST /v1/cards/claim answers with.
//
// ─── Why a test about an envelope ────────────────────────────────────────
//
// The handler built its response as a map literal — `{"card": ..., "alsoHeld":
// n}` — and the phone app's client declared the call as returning a card:
//
//	claim: (loginId) => http.post<ApiCard>('/cards/claim', { loginId })
//
// Neither side is wrong in its own language. Go marshalled a valid envelope,
// TypeScript compiled a valid type, and nothing joins the two. So the app read
// `.loginId` off the envelope, got undefined, and passed it to
// AsyncStorage.setItem, which throws on a value that is not a string.
//
// The result is the worst shape of failure this codebase keeps finding: the
// card really did change hands on the server, and the customer was shown an
// error. Retrying returns "that code already belongs to an account" — which is
// now true, and reads like the claim failed twice.
//
// Same lesson as TestEveryMoneyTheAppReadsIsCalledAmount next door, and the
// same fix: the shape is asserted here, because here is the only place it can
// be.
func TestAClaimAnswersWithAnEnvelopeAndNotABareCard(t *testing.T) {
	raw, err := json.Marshal(claimResponse{
		Card:     cardResponse{ID: "c-1", LoginID: "NLAHMED0000@nl"},
		AlsoHeld: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	// The card is nested. An app reading the top level for a code finds
	// nothing, which is exactly what happened.
	if !strings.Contains(got, `"card":{`) {
		t.Errorf("no nested card in %s", got)
	}
	if strings.HasPrefix(got, `{"id":`) {
		t.Errorf("the card is at the top level: %s\n"+
			"The app's client declares an envelope and would read undefined "+
			"for every field.", got)
	}

	var back struct {
		Card struct {
			LoginID string `json:"loginId"`
		} `json:"card"`
		AlsoHeld int `json:"alsoHeld"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Card.LoginID != "NLAHMED0000@nl" {
		t.Errorf("loginId = %q, want the code", back.Card.LoginID)
	}
	if back.AlsoHeld != 2 {
		t.Errorf("alsoHeld = %d, want 2", back.AlsoHeld)
	}
}

// alsoHeld is sent even when it is zero.
//
// With `omitempty` the key disappears for the common case of a customer
// claiming their first code, and the app reads undefined. It happens to cope —
// `result.alsoHeld ?? 0` — but that is the app being careful about a value the
// server chose not to send, which is the arrangement that produced blank
// package icons on every row of the catalogue.
//
// A number that is always present is a number nobody has to be careful about.
func TestAClaimAlwaysSaysHowManyCodesAreHeld(t *testing.T) {
	raw, err := json.Marshal(claimResponse{Card: cardResponse{ID: "c-1"}, AlsoHeld: 0})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"alsoHeld":0`) {
		t.Errorf("alsoHeld is missing from %s", raw)
	}
}

// The gift flag is sent for every card, false included.
//
// The "my codes" screen labels each row as the customer's own or as one bought
// for somebody else. With omitempty, false vanishes, TypeScript reads
// undefined, and `=== true` is false — so every row would be labelled "yours",
// including the gifts. Silently, and on the one screen built to tell them
// apart.
func TestACardAlwaysSaysWhetherItIsAGift(t *testing.T) {
	for _, tc := range []struct {
		name string
		give bool
		want string
	}{
		{"a gift", true, `"forSomeoneElse":true`},
		{"the customer's own", false, `"forSomeoneElse":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(cardResponse{ID: "c-1", ForSomeoneElse: tc.give})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), tc.want) {
				t.Errorf("want %s in %s", tc.want, raw)
			}
		})
	}
}
