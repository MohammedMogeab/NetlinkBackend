#!/bin/bash
# publish-release.sh — put a netlinkctl release on get.netlinks.dev, from here.
#
#   ./deploy/publish-release.sh -host mohammedmogeab@100.111.51.51
#   ./deploy/publish-release.sh -host … -version v1.0.0
#   ./deploy/publish-release.sh -host … -dry-run
#
# ─── Why this exists next to release.yml ─────────────────────────────────
#
# release.yml does the same thing from GitHub Actions, and needs four secrets in
# the repository — Tailscale OAuth for both halves, an SSH key and the host. Until
# those are set it fails at the first step:
#
#     Error: OAuth identity empty
#
# That is a fine thing to fix, and it is not a reason for the team to have no tool
# in the meantime. This publishes from a laptop that is already on the tailnet,
# which is the same place app.yml is run from.
#
# It deliberately keeps the one ordering rule that matters, for the same reason
# the workflow does: the binaries go up first, and VERSION is written last, on its
# own. VERSION is what an install with no NETLINK_VERSION reads. Written first, it
# names a release whose files are not all there, and every `curl … | sh` in the
# next few minutes fails on a 404 for the version the server just called current.

set -euo pipefail

HOST=""
VERSION=""
DRY_RUN=0
DIR=/var/www/netlink-downloads

while [ $# -gt 0 ]; do
	case "$1" in
	-host | --host)
		HOST="${2:-}"
		shift 2
		;;
	-version | --version)
		VERSION="${2:-}"
		shift 2
		;;
	-dry-run | --dry-run)
		DRY_RUN=1
		shift
		;;
	-h | --help)
		sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "unknown argument: $1" >&2
		exit 2
		;;
	esac
done

die() {
	printf '\npublish failed: %s\n\n' "$*" >&2
	exit 1
}

say() { printf '%s\n' "$*" >&2; }

[ -n "$HOST" ] || die "-host is required, e.g. -host mohammedmogeab@100.111.51.51

  The tailnet address, not the public one. base.yml closed the public SSH
  port, which is why release.yml has to join the tailnet before it can do
  any of this."

cd "$(dirname "$0")/.."

# ─── The version has to come from a tag ──────────────────────────────────
#
# Not from a flag with a free-text default. The number in `netlinkctl -version`
# is what somebody quotes in a bug report, and it has to lead back to a commit.
if [ -z "$VERSION" ]; then
	VERSION=$(git describe --tags --exact-match 2>/dev/null || true)
	[ -n "$VERSION" ] || die "HEAD has no tag, so there is nothing to call this release.

  Either tag it:
    git tag -a v0.1.0 -m 'first release'
  or name one that already exists:
    $0 -host $HOST -version v0.1.0"
fi

case "$VERSION" in
v[0-9]*) ;;
*) die "\"$VERSION\" does not look like a version. They start with v, e.g. v0.1.0." ;;
esac

# A dirty tree would produce a binary whose -version says "-dirty" while the
# directory it is published under says otherwise. Refused, because the whole
# point of stamping a version is that it identifies something.
if [ -n "$(git status --porcelain)" ]; then
	git status --short >&2
	die "the working tree has uncommitted changes.

  A binary built from this would report itself as modified while being
  published as $VERSION. Commit or stash first."
fi

say ""
say "publishing $VERSION to $HOST"
say ""

# ─── Build ───────────────────────────────────────────────────────────────

say "building…"
make release VERSION="$VERSION" >/dev/null || die "the build failed"

[ -f "dist/SHA256SUMS" ] || die "dist/SHA256SUMS is missing; the build did not finish"

# Proof the binaries run and carry the right version, before any of them reaches
# a laptop. A wrong -ldflags is silent otherwise.
if [ "$(uname -s)" = "Linux" ]; then
	chmod +x dist/netlinkctl-linux-amd64
	got=$(./dist/netlinkctl-linux-amd64 -version)
	say "  built: $got"
	case "$got" in
	*"$VERSION"*) ;;
	*) die "the binary reports \"$got\" but is being published as $VERSION" ;;
	esac
fi

if [ "$DRY_RUN" -eq 1 ]; then
	say ""
	say "dry run. Built, checked, and nothing uploaded:"
	ls -la dist/ >&2
	exit 0
fi

# ─── Upload ──────────────────────────────────────────────────────────────

say ""
say "uploading…"

# shellcheck disable=SC2029  # $DIR expanding here is the point: it becomes a
# literal path in the remote command rather than a variable the server has to have.
ssh "$HOST" "test -f '$DIR/install.sh'" 2>/dev/null || die "install.sh is not on the server.

  Run app.yml first — it creates $DIR, installs both install
  scripts and points them at the right host. Publishing binaries without
  them gives a download host nobody can install from."

# scp cannot sudo, and the download directory is root-owned 0755 so nginx can
# read it and nothing else can write it. So: copy to a staging area the deploy
# user owns, then install with sudo.
ssh "$HOST" "rm -rf /tmp/nl-release && mkdir -p /tmp/nl-release"
scp -q dist/netlinkctl-* dist/SHA256SUMS "$HOST:/tmp/nl-release/"

# shellcheck disable=SC2029  # deliberate: $DIR and $VERSION are local and must
# arrive as literals. The server knows neither.
ssh "$HOST" "set -eu
	sudo mkdir -p '$DIR/$VERSION'
	sudo install -o root -g root -m 0644 /tmp/nl-release/* '$DIR/$VERSION/'
	rm -rf /tmp/nl-release"

say "  binaries in place"

# ─── And only now, VERSION ───────────────────────────────────────────────
#
# Installed rather than redirected into, so the replacement is one operation. A
# reader arriving mid-write of the live file gets half a version string.
# shellcheck disable=SC2029  # as above: the version has to be a literal here.
ssh "$HOST" "set -eu
	printf '%s\n' '$VERSION' > /tmp/nl-VERSION
	sudo install -o root -g root -m 0644 /tmp/nl-VERSION '$DIR/VERSION'
	rm -f /tmp/nl-VERSION"

say "  VERSION now says $VERSION"

# ─── Prove it from outside ───────────────────────────────────────────────
#
# A release is not finished when the files are on disk. It is finished when
# somebody on the ordinary internet can install it — over TLS, through nginx,
# from outside the tailnet. That is what the team will actually do.
say ""
say "checking from the public internet…"

# Read out of install.sh rather than hard-coded, so this and the script the team
# actually runs cannot disagree about where the release lives.
# shellcheck disable=SC2016  # single quotes are right: this is a sed script.
base=$(sed -n 's/^BASE="\${NETLINK_BASE:-\(.*\)}"$/\1/p' deploy/install.sh)
base=${base:-https://get.netlinks.dev}

published=$(curl -fsSL "$base/VERSION" | tr -d '\r\n ') ||
	die "$base/VERSION could not be read.

  The files are uploaded. Something about nginx or DNS is not right, so
  check app.yml ran and the certificate exists."

if [ "$published" != "$VERSION" ]; then
	die "$base/VERSION says \"$published\", expected $VERSION"
fi

say "  $base/VERSION -> $published"

if ! curl -fsSL -o /dev/null "$base/$VERSION/SHA256SUMS"; then
	die "the checksum list is not readable at $base/$VERSION/SHA256SUMS"
fi
say "  checksums readable"

say ""
say "published. The team installs it with:"
say ""
say "  curl -fsSL $base | sh"
say "  irm $base/install.ps1 | iex        (Windows)"
say ""
