#!/bin/sh
# Create the key that signs releases. Run once, ever.
#
#     sh deploy/make-release-key.sh
#
# ─── What this is for ────────────────────────────────────────────────────
#
# install.sh checks every download against SHA256SUMS. That catches a truncated
# download and an accidentally corrupted file, and it catches nothing at all
# about an attacker — because SHA256SUMS is served from the same host as the
# binaries. Whoever can replace one can replace the other, and the checksum will
# match perfectly.
#
# Signing splits those two things apart. The signature can only be made by
# somebody holding this private key, which is not on the download host and never
# goes near it.
#
# ─── What it still does not fix ──────────────────────────────────────────
#
# Said plainly, because a security measure that is oversold is worse than none.
#
# `curl -fsSL https://get.netlinks.dev | sh` trusts that host completely for the
# first fetch: an attacker who owns it serves an install.sh with the checking
# removed, and no signature can prevent that. What signing gives you is:
#
#   * A partial compromise is caught. Write access to the version directories
#     without write access to install.sh is the realistic case, and it is now
#     detected rather than invisible.
#   * A binary can be verified after the fact, by anybody, at any time.
#   * install.sh taken from the repository — where the public key also lives,
#     in git history, reviewable — verifies downloads from a host that may
#     since have been compromised.
#
# ─── Why ECDSA P-256 and not Ed25519 ─────────────────────────────────────
#
# Ed25519 is the better algorithm and the wrong choice here. macOS ships
# LibreSSL as `openssl`, where Ed25519 support through `pkeyutl -rawin` is
# patchy and version-dependent. `openssl dgst -sha256 -verify` with P-256 works
# on every openssl and LibreSSL anybody on this team will have, with nothing to
# install.
#
# A signature nobody can check is decoration.

set -eu

KEY=${1:-release.key}
PUB=deploy/release-key.pub

if [ -e "$KEY" ]; then
	echo "$KEY already exists. Refusing to overwrite a release key." >&2
	echo "" >&2
	echo "If you mean to rotate, move the old one aside first and remember" >&2
	echo "that every release signed with it stops verifying." >&2
	exit 1
fi

command -v openssl >/dev/null 2>&1 || {
	echo "openssl is not installed." >&2
	exit 1
}

umask 077
openssl ecparam -name prime256v1 -genkey -noout -out "$KEY"

umask 022
openssl ec -in "$KEY" -pubout -out "$PUB" 2>/dev/null

cat <<EOF

Wrote:
  $KEY   the PRIVATE key. Keep it off the download host, off the server,
                  and out of this repository.
  $PUB   the public key. Commit this.

Fingerprint (put this in ADMIN-GUIDE.md so it can be compared by hand):

  $(openssl pkey -pubin -in "$PUB" -outform DER 2>/dev/null | openssl dgst -sha256 | sed 's/^.*= //')

Next:
  1. git add $PUB && commit it.
  2. Put the private key somewhere durable and offline. If it is lost, every
     future release needs a new key and every install.sh needs updating.
  3. For releases from CI, add it as the NETLINK_RELEASE_KEY secret:
       gh secret set NETLINK_RELEASE_KEY < $KEY
  4. Publish with:
       deploy/publish-release.sh -key-file $KEY

EOF
