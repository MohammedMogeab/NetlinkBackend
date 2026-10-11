package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
)

// A package always arrives with an icon.
//
// Every package on staging has an empty icon_type column. The field was
// declared `omitempty`, so the key vanished from the JSON, and the app's
// packages list drew an icon chip with no glyph in it — a plain orange
// circle on every row. Nothing logged, nothing failed, and the only way
// anybody found out was a screenshot.
//
// Two halves to the fix and both are tested: the server always sends a
// value, and the app defaults again on receipt (adapters.test.ts). Either
// alone leaves the other free to put the hole back.
func TestAPackageWithNoIconStillSendsOne(t *testing.T) {
	p := catalog.Package{
		ID:       uuid.New(),
		IconType: "", // what the database actually holds today
	}

	raw, err := json.Marshal(toPackage(p, "ar"))
	if err != nil {
		t.Fatalf("could not marshal: %v", err)
	}
	got := string(raw)

	if !strings.Contains(got, `"iconType":"basic"`) {
		t.Errorf("a package with no icon must still name one, or the app "+
			"renders an empty circle.\ngot: %s", got)
	}
}

func TestAPackageKeepsTheIconItWasGiven(t *testing.T) {
	p := catalog.Package{ID: uuid.New(), IconType: "mega"}

	raw, err := json.Marshal(toPackage(p, "ar"))
	if err != nil {
		t.Fatalf("could not marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"iconType":"mega"`) {
		t.Errorf("the chosen icon was replaced by the default.\ngot: %s", raw)
	}
}

// Whitespace is not an icon.
//
// A package edited by hand through the dashboard can end up with " " in the
// column, which is not empty and is not an icon either. The app would index
// its table with " " and be back to the blank circle.
func TestAnIconOfSpacesIsNotAnIcon(t *testing.T) {
	p := catalog.Package{ID: uuid.New(), IconType: "   "}

	raw, err := json.Marshal(toPackage(p, "ar"))
	if err != nil {
		t.Fatalf("could not marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"iconType":"basic"`) {
		t.Errorf("whitespace was treated as a real icon.\ngot: %s", raw)
	}
}
