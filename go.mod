module github.com/MohammedMogeab/NetlinkBackend

go 1.26.0

// The exact toolchain, not just the minimum language version.
//
// `go 1.26.0` above only says "1.26 or newer". That is not enough: every
// release before 1.26.6 has known holes in crypto/tls, net/http and net/url,
// which is most of what this server is. Naming the patch level here means the
// build fails if the toolchain is older, instead of shipping quietly.
//
// deploy/Dockerfile and .github/workflows/ci.yml repeat this number because
// neither can read it from here. The `versions` job in ci.yml fails if they
// disagree.
toolchain go1.26.11

require (
	github.com/google/uuid v1.6.0
	github.com/jackc/pgx/v5 v5.11.0
	golang.org/x/crypto v0.57.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	golang.org/x/sync v0.23.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
)
