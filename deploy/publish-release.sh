#!/bin/bash
# publish-release.sh — put a netlinkctl release on get.netlinks.dev, from here.
#
#   ./deploy/publish-release.sh -host mohammedmogeab@100.111.51.51
#   ./deploy/publish-release.sh -host … -version v1.0.0
#   ./deploy/publish-release.sh -host … -dry-run
#
# ─── On a Windows machine it takes two shells ────────────────────────────
#
# Neither shell here can do the whole job, and the reason is worth writing down
# because the error messages do not say it:
#
#   Git Bash  has Go, and is not on the tailnet. `ssh 100.111.51.51` gives
#             "connect to host … port 22: Permission denied".
#   WSL       is on the tailnet (it runs the Ansible plays), and has no Go.
#             `bash` typed in PowerShell is THIS shell, not Git Bash — which is
#             why running this script from PowerShell reports "go is not
#             installed" on a machine where Go plainly works.
#
# So build where Go is, upload where the network is:
#
#   # in Git Bash
#   bash deploy/publish-release.sh -build-only
#
#   # in WSL
#   bash deploy/publish-release.sh -upload-only -host mohammedmogeab@100.111.51.51
#
# -upload-only takes the version from dist/VERSION, so the two halves cannot
# disagree about what is being published. Installing Go in WSL removes the split
# and lets one command do both; until then this is the path that needs nothing
# new installed.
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
SSH_KEY=""
DRY_RUN=0
BUILD_ONLY=0
UPLOAD_ONLY=0
DIR=/var/www/netlink-downloads

# The signing key. From the environment as well as a flag, because in CI it
# arrives as a secret and a secret on a command line is a secret in the
# process list.
SIGN_KEY=${NETLINK_RELEASE_KEY_FILE:-}
UNSIGNED=0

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
	-key | --key)
		SSH_KEY="${2:-}"
		shift 2
		;;
	-key-file | --key-file)
		SIGN_KEY="${2:-}"
		shift 2
		;;
	-unsigned | --unsigned)
		UNSIGNED=1
		shift
		;;
	-dry-run | --dry-run)
		DRY_RUN=1
		shift
		;;
	-build-only | --build-only)
		# What `make release` calls. Builds and stops, with no -host needed.
		BUILD_ONLY=1
		shift
		;;
	-upload-only | --upload-only)
		# Uploads a dist/ that is already built. See the note below about the
		# two shells on a Windows machine.
		UPLOAD_ONLY=1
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

# ─── Reaching the server ─────────────────────────────────────────────────

# remote runs one command there. scp_up copies files.
#
# Both go through here so the key is applied in exactly one place. The first
# version called ssh directly and had no way to pass a key at all, which is how
# the failure below happened.
remote() {
	if [ -n "$SSH_KEY" ]; then
		ssh -i "$SSH_KEY" -o ConnectTimeout=15 "$HOST" "$@"
	else
		ssh -o ConnectTimeout=15 "$HOST" "$@"
	fi
}

scp_up() {
	# Not -q. The five binaries are about 30 MB and the tunnel is not fast — the
	# first real run took nearly two minutes, during which a quiet scp looks
	# exactly like a hung one. It was reported as stuck, and it was not.
	#
	# scp only draws its progress meter on a terminal, so this stays silent when
	# the output is a log or a pipe.
	if [ -n "$SSH_KEY" ]; then
		scp -i "$SSH_KEY" -o ConnectTimeout=15 "$@"
	else
		scp -o ConnectTimeout=15 "$@"
	fi
}

# find_key reads the key out of the Ansible inventory when -key was not given.
#
# One source of truth for how this server is reached. The inventory already says
#
#   ansible_ssh_private_key_file=~/.ssh/the hosting provider
#
# and there is no ~/.ssh/config, so plain `ssh` tries the default names, finds
# nothing, and fails with "Permission denied (publickey)" — on a machine where
# ansible connects perfectly. Reading it from the same file removes the puzzle.
find_key() {
	inv=deploy/ansible/inventory.ini
	[ -f "$inv" ] || return 0

	k=$(sed -n 's/.*ansible_ssh_private_key_file=\([^ ]*\).*/\1/p' "$inv" | head -1)
	[ -n "$k" ] || return 0

	# The inventory writes ~, which ansible expands and sh does not.
	#
	# shellcheck disable=SC2088  # not an expansion: this matches a literal "~/"
	# at the start of a string read out of a file, which is exactly the case that
	# needs handling.
	case "$k" in
	"~/"*) k="$HOME/${k#\~/}" ;;
	esac

	[ -f "$k" ] || return 0
	printf '%s\n' "$k"
}

# ─── Building ────────────────────────────────────────────────────────────

# The platforms the team actually uses. Windows is included because half of the
# team is on it, and leaving it out would mean "install the tool" started with
# "install WSL first".
PLATFORMS="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64"

# build_release cross-compiles netlinkctl into dist/ and writes the checksums.
#
# Here rather than in the Makefile, because `make` is not installed on Windows and
# this is run from a Windows laptop. The first version called `make release` and
# failed with "make: command not found" on the one machine it had to work on. The
# Makefile's release target now calls this script, so there is one implementation
# and both entry points behave the same.
build_release() {
	version="$1"

	command -v go >/dev/null 2>&1 || die "go is not installed, so nothing can be built."

	rm -rf dist
	mkdir -p dist

	for p in $PLATFORMS; do
		os=${p%/*}
		arch=${p#*/}
		ext=""
		[ "$os" = "windows" ] && ext=".exe"
		out="dist/netlinkctl-$os-$arch$ext"

		say "  $out"

		# CGO_ENABLED=0 so each result is one static file with no libc to match.
		# A dynamically linked binary built here fails on an older glibc with
		# "version `GLIBC_2.38' not found", which is a confusing way to learn
		# about linking.
		#
		# -trimpath so the binary does not carry the absolute paths of this
		# machine, which on Windows include a user name.
		CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
			go build -trimpath \
			-ldflags "-s -w -X main.version=$version" \
			-o "$out" ./cmd/netlinkctl ||
			die "the build for $os/$arch failed"
	done

	(cd dist && sha256sum netlinkctl-* >SHA256SUMS) ||
		die "could not write the checksums"

	sign_checksums

	printf '%s\n' "$version" >dist/VERSION

	# Alongside the binaries so the release is self-contained — useful when
	# somebody has to publish by hand from an artifact.
	cp deploy/install.sh deploy/install.ps1 dist/

	[ -f dist/SHA256SUMS ] || die "SHA256SUMS is missing; the build did not finish"
}

# ─── Signing ─────────────────────────────────────────────────────────────

# sign_checksums signs SHA256SUMS so a download can be checked against a key
# that never touches the download host.
#
# Without it, SHA256SUMS sits beside the binaries it describes: anybody able to
# replace one can replace the other, and the checksum matches perfectly. The
# checksum catches a truncated download. Only the signature catches an attacker.
#
# deploy/make-release-key.sh explains what this still does not fix - chiefly
# that `curl | sh` trusts the host for the first fetch no matter what.
sign_checksums() {
	if [ "$UNSIGNED" = 1 ]; then
		warn "publishing UNSIGNED, because -unsigned was given."
		warn "Anybody who can write to the download host can replace a binary"
		warn "and its checksum together, and nothing will notice."
		return 0
	fi

	if [ -z "$SIGN_KEY" ]; then
		die "no signing key.

  Pass -key-file <path>, or set NETLINK_RELEASE_KEY_FILE.

  Refusing to publish unsigned by default: a checksum served from the same
  host as the binary proves the download was not truncated and nothing else.

  To create the key once:   sh deploy/make-release-key.sh
  To publish without one:   add -unsigned, and read what that means first."
	fi

	[ -f "$SIGN_KEY" ] || die "the signing key $SIGN_KEY does not exist"

	command -v openssl >/dev/null 2>&1 ||
		die "openssl is not installed, so the release cannot be signed"

	openssl dgst -sha256 -sign "$SIGN_KEY" 		-out dist/SHA256SUMS.sig dist/SHA256SUMS ||
		die "signing SHA256SUMS failed"

	# Verified immediately, against the committed public key rather than the
	# private one. Signing with a key whose public half is not the one install.sh
	# carries produces a release that fails for every single person, and finding
	# that out here costs nothing.
	if [ -f deploy/release-key.pub ]; then
		openssl dgst -sha256 -verify deploy/release-key.pub 			-signature dist/SHA256SUMS.sig dist/SHA256SUMS >/dev/null 2>&1 ||
			die "the signature does not verify against deploy/release-key.pub.

  The key you signed with is not the one install.sh checks against, so this
  release would fail for everybody. Check -key-file."
		say "  signed, and verified against the committed public key"
	else
		warn "deploy/release-key.pub is missing, so the signature could not be"
		warn "checked against what install.sh will use. Run make-release-key.sh."
	fi
}

# native_platform names the build for the machine this is running on, in the same
# os-arch form as the file names.
native_platform() {
	os=$(uname -s | tr '[:upper:]' '[:lower:]')
	arch=$(uname -m)

	case "$os" in
	linux) os=linux ;;
	darwin) os=darwin ;;
	# Git Bash reports MINGW64_NT-10.0. The binary it can run is the .exe.
	mingw* | msys* | cygwin*) os=windows ;;
	*) os=unknown ;;
	esac

	case "$arch" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	esac

	if [ "$os" = "windows" ]; then
		printf '%s-%s.exe\n' "$os" "$arch"
	else
		printf '%s-%s\n' "$os" "$arch"
	fi
}

# Into the repository root first, so every git command and relative path below
# means the same thing regardless of where this was called from.
cd "$(dirname "$0")/.."

if [ "$BUILD_ONLY" -eq 0 ] && [ -z "$HOST" ]; then
	die "-host is required, e.g. -host mohammedmogeab@100.111.51.51

  The tailnet address, not the public one. base.yml closed the public SSH
  port, which is why release.yml has to join the tailnet before it can do
  any of this.

  To only build, with no server involved:
    $0 -build-only"
fi

# ─── The version has to come from a tag ──────────────────────────────────
#
# Not from a flag with a free-text default. The number in `netlinkctl -version`
# is what somebody quotes in a bug report, and it has to lead back to a commit.
# ─── Uploading what was already built ───────────────────────────────────
#
# The version comes from dist/VERSION, not from git and not from a flag. The
# build half decided what this release is called; letting the upload half decide
# again is how a directory named v0.1.0 ends up holding binaries that report
# something else.
if [ "$UPLOAD_ONLY" -eq 1 ]; then
	[ -f dist/VERSION ] || die "there is no dist/VERSION, so nothing has been built here.

  Build it first, in a shell that has Go:
    bash deploy/publish-release.sh -build-only"

	[ -f dist/SHA256SUMS ] || die "dist/ has no SHA256SUMS; the build did not finish."

	built=$(tr -d '\r\n ' <dist/VERSION)

	if [ -n "$VERSION" ] && [ "$VERSION" != "$built" ]; then
		die "you asked to publish $VERSION and dist/ holds $built.

  Rebuild, or drop -version and publish what is actually there."
	fi
	VERSION="$built"

	case "$VERSION" in
	v[0-9]*) ;;
	*) die "dist/ holds \"$VERSION\", which is a development build, not a release.

  Tag the commit and build again:
    git tag -a v0.1.0 -m 'first release'
    bash deploy/publish-release.sh -build-only" ;;
	esac
fi

if [ -z "$VERSION" ]; then
	VERSION=$(git describe --tags --exact-match 2>/dev/null || true)
fi

if [ -z "$VERSION" ]; then
	if [ "$BUILD_ONLY" -eq 1 ]; then
		# Building during development, which is the usual case for `make
		# release`. A commit hash with -dirty is the honest answer, and it is
		# what `netlinkctl -version` will then report.
		VERSION=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
	else
		# "HEAD has no tag" on its own sends people looking for a missing tag
		# when usually the tag exists and a commit was made after it — which is
		# what happens every time somebody tags, notices one more fix, and
		# commits it. So: say which tag, how far behind, and whether moving it
		# is safe.
		near=$(git describe --tags --abbrev=0 2>/dev/null || true)
		if [ -n "$near" ]; then
			behind=$(git rev-list --count "$near"..HEAD 2>/dev/null || echo "?")
			pushed="it has already been pushed, so move it only if you are sure"
			if ! git ls-remote --tags origin 2>/dev/null |
				grep -q "refs/tags/$near$"; then
				pushed="it has not been pushed, so moving it is safe"
			fi

			die "HEAD is $behind commit(s) past $near, so it has no tag of its own.

  $near -> $(git rev-parse --short "$near^{commit}")
  HEAD   -> $(git rev-parse --short HEAD)

  Most likely you tagged, then committed something else. Move the tag to
  what you are actually publishing ($pushed):

    git tag -f -a $near -m 'first release'

  Or publish under a new number:

    git tag -a v0.2.0 -m 'what changed'"
		fi

		die "HEAD has no tag, and there are no tags at all yet.

  Tag it:
    git tag -a v0.1.0 -m 'first release'"
	fi
fi

# Only publishing insists on a version number. A development build is allowed to
# be called a commit hash, because nothing is being published under that name.
if [ "$BUILD_ONLY" -eq 0 ]; then
	case "$VERSION" in
	v[0-9]*) ;;
	*) die "\"$VERSION\" does not look like a version. They start with v, e.g. v0.1.0." ;;
	esac
fi

# A dirty tree would produce a binary whose -version says "-dirty" while the
# directory it is published under says otherwise. Refused, because the whole
# point of stamping a version is that it identifies something.
#
# Not when only building. `make release` is run during development on a tree that
# is nearly always dirty, and refusing there would make the target useless.
if [ "$BUILD_ONLY" -eq 0 ] && [ -n "$(git status --porcelain)" ]; then
	git status --short >&2
	die "the working tree has uncommitted changes.

  A binary built from this would report itself as modified while being
  published as $VERSION. Commit or stash first."
fi

say ""
if [ "$BUILD_ONLY" -eq 1 ]; then
	say "building $VERSION"
else
	say "publishing $VERSION to $HOST"
fi
say ""

# ─── Build ───────────────────────────────────────────────────────────────

if [ "$UPLOAD_ONLY" -eq 1 ]; then
	say "using the build already in dist/ ($VERSION)"
else
	say "building…"
	build_release "$VERSION"
fi

# Proof a binary runs and carries the right version, before any of them reaches a
# laptop. A wrong -ldflags is otherwise completely silent.
#
# The build for this machine, whichever that is. Running a darwin binary on Linux
# only proves that the kernel refuses it.
#
# This matters most in -upload-only, where the binaries were built somewhere else
# entirely: it is the one check that the dist/ being uploaded is the dist/ that
# was meant, and not a stale one from a previous version.
native="dist/netlinkctl-$(native_platform)"
if [ -f "$native" ] && { [ -x "$native" ] || chmod +x "$native" 2>/dev/null; }; then
	got=$("./$native" -version) || die "the build for this machine does not run"
	say "  checked: $got"
	case "$got" in
	*"$VERSION"*) ;;
	*) die "the binary reports \"$got\" but is being published as $VERSION.

  dist/ is left over from a different build. Build again." ;;
	esac
else
	say "  (no build for this machine, so none was run)"
fi

if [ "$BUILD_ONLY" -eq 1 ]; then
	say ""
	say "built $VERSION:"
	(cd dist && cat SHA256SUMS) >&2
	exit 0
fi

if [ "$DRY_RUN" -eq 1 ]; then
	say ""
	say "dry run. Built, checked, and nothing uploaded:"
	ls -la dist/ >&2
	exit 0
fi

# ─── Upload ──────────────────────────────────────────────────────────────

say ""

# ─── Can we get there at all ─────────────────────────────────────────────
#
# Checked on its own, and the real error shown.
#
# This used to be folded into the install.sh check below, with ssh's stderr sent
# to /dev/null — so an authentication failure was reported as "install.sh is not
# on the server", which was false and sent the reader to the wrong machine
# entirely. netlink-provision has a comment about this exact mistake: a test that
# cannot tell "missing" from "not allowed to look" is worse than no test.
if [ -z "$SSH_KEY" ]; then
	SSH_KEY=$(find_key)
	[ -z "$SSH_KEY" ] || say "using the key from the inventory: $SSH_KEY"
fi

say "connecting to $HOST…"
if ! sshout=$(remote 'echo ok' 2>&1); then
	die "cannot reach $HOST over ssh. What ssh said:

  $sshout

  If that is \"Permission denied (publickey)\", ssh has no key for this
  host. The inventory names the one ansible uses, and there is no
  ~/.ssh/config to tell plain ssh about it, so pass it:

    $0 -upload-only -host $HOST -key ~/.ssh/the hosting provider

  If it is a timeout, this shell is not on the tailnet. WSL is; Git Bash
  is not."
fi

say ""
say "uploading $(du -sh dist 2>/dev/null | cut -f1 || echo '~30M') over the tunnel — this takes a minute or two…"

# Now a real question, asked separately, with its answer trusted.
# shellcheck disable=SC2029  # $DIR expanding here is the point: it becomes a
# literal path in the remote command rather than a variable the server has to have.
if ! remote "test -f '$DIR/install.sh'"; then
	die "install.sh is not on the server at $DIR.

  Run app.yml — it creates that directory, installs both install scripts
  and points them at the right host. Publishing binaries without them
  gives a download host nobody can install from."
fi

# scp cannot sudo, and the download directory is root-owned 0755 so nginx can
# read it and nothing else can write it. So: copy to a staging area the deploy
# user owns, then install with sudo.
remote "rm -rf /tmp/nl-release && mkdir -p /tmp/nl-release"
# The signature goes up with the checksums. It is skipped silently when a
# release was deliberately published unsigned.
scp_up dist/netlinkctl-* dist/SHA256SUMS "$HOST:/tmp/nl-release/"
[ -f dist/SHA256SUMS.sig ] &&
	scp_up dist/SHA256SUMS.sig "$HOST:/tmp/nl-release/"

# shellcheck disable=SC2029  # deliberate: $DIR and $VERSION are local and must
# arrive as literals. The server knows neither.
remote "set -eu
	sudo mkdir -p '$DIR/$VERSION'
	sudo install -o root -g root -m 0644 /tmp/nl-release/* '$DIR/$VERSION/'
	rm -rf /tmp/nl-release"

say "  binaries in place"

# ─── And only now, VERSION ───────────────────────────────────────────────
#
# Installed rather than redirected into, so the replacement is one operation. A
# reader arriving mid-write of the live file gets half a version string.
# shellcheck disable=SC2029  # as above: the version has to be a literal here.
remote "set -eu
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

# Checked over the public internet, not just on disk. install.sh fetches this
# and refuses to continue without it, so a release where the signature did not
# make it up is a release nobody can install.
if [ -f dist/SHA256SUMS.sig ]; then
	if ! curl -fsSL -o /dev/null "$base/$VERSION/SHA256SUMS.sig"; then
		die "the signature is not readable at $base/$VERSION/SHA256SUMS.sig,
  so install.sh will refuse this release."
	fi
	say "  signature readable"
fi

say ""
say "published. The team installs it with:"
say ""
say "  curl -fsSL $base | sh"
say "  irm $base/install.ps1 | iex        (Windows)"
say ""
