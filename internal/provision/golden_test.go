package provision_test

import (
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
)

// The golden file is the config a real MikroTik receives, kept in the
// repository so it can be read and argued with by someone who knows RouterOS
// and does not read Go.
//
// If the builder changes, this fails until the file is regenerated:
//
//	go test ./internal/provision/ -update
//
// which means the file in the repository is never out of date.

var update = flag.Bool("update", false, "rewrite the golden config file")

func sampleConfig() provision.RouterConfig {
	return provision.RouterConfig{
		NASIdentifier:   "R7",
		RouterOSVersion: "7.14.2",

		TunnelIP:        netip.MustParseAddr("10.77.0.9"),
		ListenPort:      13231,
		ServerPublicKey: "SERVER_PUBLIC_KEY=",
		PresharedKey:    "PRESHARED_KEY=",
		ServerEndpoint:  "aaa.netlinks.dev:51820",
		ServerTunnelIP:  netip.MustParseAddr("10.77.0.1"),

		RADIUSServers: []netip.Addr{netip.MustParseAddr("10.77.0.1")},
		RADIUSSecret:  "THE_SECRET_FOR_THIS_ROUTER",
		Realm:         "nl",

		RADIUSTimeout:   3 * time.Second,
		InterimInterval: time.Minute,

		Garden: provision.BuildGarden("api.netlinks.dev", "cdn.netlinks.dev", "netlinks.dev",
			[]string{"jawali.com.ye", "jaib.com.ye"},
			[]netip.Prefix{netip.MustParsePrefix("203.0.113.10/32")}),

		Revision: 12,
	}
}

func TestGoldenConfig(t *testing.T) {
	out, err := provision.Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}

	// Redacted, because this file lives in the repository. The real config
	// carries the router's RADIUS secret and pre-shared key.
	got := provision.Redact(out)

	path := filepath.Join("testdata", "example-router.rsc")

	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\n\nRun: go test ./internal/provision/ -update", err)
	}

	if got != string(want) {
		t.Errorf("the generated config no longer matches %s.\n"+
			"If the change is intended, run:\n"+
			"    go test ./internal/provision/ -update\n"+
			"and read the diff before committing it.", path)
	}
}

// Whatever else changes, a secret must never reach the golden file.
func TestGoldenFileHasNoSecrets(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "example-router.rsc"))
	if err != nil {
		t.Skip("golden file not generated yet")
	}

	c := sampleConfig()
	for _, secret := range []string{c.RADIUSSecret, c.PresharedKey} {
		if len(secret) > 0 && contains(string(b), secret) {
			t.Errorf("a secret is in the golden file: %q", secret)
		}
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}()
}
