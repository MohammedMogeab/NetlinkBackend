package main

import (
	"os"
	"strings"
	"testing"
)

// A command that exists and is written down nowhere is a command nobody finds.
//
// This is here because it already happened: `operator set -status`, `site list`,
// `package list -all` and the two timeout flags were all real and absent from
// both the help text and the guide, so nobody knew an operator could be
// suspended. Reasoning about whether the docs are current does not work; this
// does.
func TestUsageMentionsEveryCommand(t *testing.T) {
	for name := range commands() {
		if !strings.Contains(usageText, name) {
			t.Errorf("the help text never mentions %q", name)
		}
	}
}

// The guide is the document the team actually reads, so the same rule applies to
// it. Skipped rather than failed when the file is not there, because `go test`
// can be run from a copy of the package without the repository around it.
func TestTheGuideMentionsEveryCommand(t *testing.T) {
	guide, err := os.ReadFile("../../ADMIN-GUIDE.md")
	if err != nil {
		t.Skipf("ADMIN-GUIDE.md not readable from here: %v", err)
	}

	for name := range commands() {
		if !strings.Contains(string(guide), name) {
			t.Errorf("ADMIN-GUIDE.md never mentions %q", name)
		}
	}
}

// Nothing enforces that a flag is documented — flag sets are built inside each
// command and there is no way to list them without running it. So this checks
// the one thing that can be checked cheaply and that has bitten us: a flag named
// in the help text must be one the guide explains too.
func TestEveryFlagInTheHelpTextIsInTheGuide(t *testing.T) {
	guide, err := os.ReadFile("../../ADMIN-GUIDE.md")
	if err != nil {
		t.Skipf("ADMIN-GUIDE.md not readable from here: %v", err)
	}

	seen := map[string]bool{}
	for _, field := range strings.Fields(usageText) {
		flag := strings.Trim(field, "[]")
		if !strings.HasPrefix(flag, "-") || seen[flag] {
			continue
		}
		seen[flag] = true

		if !strings.Contains(string(guide), flag) {
			t.Errorf("the help text offers %s and the guide never explains it", flag)
		}
	}

	// A guard on the guard: if the parsing above ever stops finding flags, the
	// test would pass by checking nothing at all.
	if len(seen) < 20 {
		t.Fatalf("only found %d flags in the help text; the parsing is wrong", len(seen))
	}
}
