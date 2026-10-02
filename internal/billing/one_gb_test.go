package billing_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A GB is 10^9 everywhere, or it is 10^9 nowhere.
//
// BytesPerGB existed, was commented "10^9, not 2^30", and had a test asserting
// it. None of that helped: six other files wrote 1024*1024*1024 by hand.
//
//	cmd/netlink-admin      created packages in GiB, and listed them in GiB
//	cmd/netlinkctl         created packages in GiB
//	internal/api           described them in GiB
//	internal/store         described them in GiB
//	web/src/pages/Packages created them in GiB, and listed them in GiB
//
// So `-data-gb 1` stored 1,073,741,824 bytes, every screen divided by 2^30 and
// printed "1.00 GB", and the number looked right from both ends. Meanwhile
// Amount() invoices the operator at 10^9 per GB. 7.4% of every package, given
// away on every package ever sold, invisible because the two mistakes cancelled
// in the only place anyone looked.
//
// A constant nobody is obliged to use is a suggestion. This test is the
// obligation: it reads the source and fails on a hand-rolled gigabyte.
func TestNothingDefinesAGigabyteAsTwoToThePowerThirty(t *testing.T) {
	root := filepath.Join("..", "..")

	// 1024*1024*1024 in any spacing, and the shift form.
	gib := regexp.MustCompile(`1024\s*\*\s*1024\s*\*\s*1024|1\s*<<\s*30`)

	// Comments are skipped, because the files that got this wrong now carry a
	// comment explaining what they got wrong — and a check that matches its own
	// documentation fails on a corrected file. Same trap as ci.yml's
	// absolute-URL check, which strips comments first for exactly this reason.
	comment := regexp.MustCompile(`^\s*(//|\*|/\*|#)`)

	// _test.go files are skipped, and that is not laziness. 2^30 is genuinely
	// correct in some of them: internal/domain tests RADIUS gigaword wrapping,
	// where the counter really is binary and 1<<30 is the value under test, not
	// a gigabyte of somebody's data. The bug this guards against is in the code
	// that writes data_limit_bytes and the code that prints it, and neither of
	// those lives in a test.
	isTest := func(name string) bool { return strings.HasSuffix(name, "_test.go") }

	// Prove the matcher can fire before trusting it not to.
	//
	// A scanner with a broken pattern reports a clean tree and is
	// indistinguishable from a clean tree. That has happened twice here
	// already — a default-port test that asserted nothing, and a mutation that
	// inserted a comment inside an SQL column list and so mutated nothing. So
	// these are the lines this test was written to catch, as they were.
	for _, bad := range []string{
		"\tv := int64(gb * 1024 * 1024 * 1024)",
		"\tconst gb = 1024 * 1024 * 1024",
		`		body["dataLimitBytes"] = int64(*dataGB * 1024 * 1024 * 1024)`,
		"const GB = 1024 * 1024 * 1024;",
		"const oneGig = 1 << 30",
	} {
		if !gib.MatchString(bad) {
			t.Fatalf("the matcher does not catch %q, so a clean result means nothing", bad)
		}
		if comment.MatchString(bad) {
			t.Fatalf("%q was treated as a comment", bad)
		}
	}
	// And that it does not fire on the right answer.
	for _, good := range []string{
		"\tv := int64(gb * billing.BytesPerGB)",
		"const GB = 1_000_000_000;",
	} {
		if gib.MatchString(good) {
			t.Fatalf("the matcher fires on the correct form %q", good)
		}
	}

	var found []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case "node_modules", ".git", "dist", "bin", "web_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(info.Name()) {
		case ".go", ".ts", ".tsx":
		default:
			return nil
		}
		if isTest(info.Name()) {
			return nil
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}

		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for i, line := range strings.Split(string(body), "\n") {
			if comment.MatchString(line) {
				continue
			}
			if gib.MatchString(line) {
				found = append(found,
					rel+":"+itoa(i+1)+"  "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}

	if len(found) > 0 {
		t.Errorf("%d place(s) define a gigabyte as 2^30:\n  %s\n\n"+
			"A GB is 10^9. In Go use billing.BytesPerGB; in the dashboard use "+
			"the GB constant in web/src/pages/Packages.tsx, which must equal it. "+
			"If this is genuinely not about gigabytes, add the file to the "+
			"allowed list above and say why.",
			len(found), strings.Join(found, "\n  "))
	}
}

// itoa, rather than strconv, to keep the import list of this file to what it
// is actually about.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
