#!/bin/sh
# MACH one-line installer. Run it from the project you want MACH in:
#
#   curl -fsSL https://raw.githubusercontent.com/swiftj/mach-harness/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/swiftj/mach-harness/main/install.sh | sh -s -- uninstall
#
# MACH is one program, mach. This script downloads it, checks it, puts it at .factory/bin/mach and runs
# `.factory/bin/mach install`. Arguments are passed to mach: the command (install, the default; scaffold, upgrade,
# uninstall, installed, programs) and its flags (--dry-run, --force, --no-studio, --no-floor, --share-settings,
# --isolation ...). Once MACH is in the project, every command but install and scaffold runs the program already there.
#
# What it installs: the newest MACH release, or MACH_VERSION=<x.y.z>. It downloads that release's mach-darwin-arm64 and
# SHA256SUMS, checks the program against the checksum and, when the GitHub CLI is available, verifies its build
# provenance with gh attestation verify (the same rule and words mach uses for the apps). A GitHub CLI that could not
# reach GitHub's attestation service, or was refused by it, counts as no GitHub CLI. All of this happens before the
# program runs; anything that fails is refused, nothing is installed and the downloads are removed.
#
# MACH is released for macOS on Apple silicon only. Anywhere else this script says so and how to build mach from a
# checkout of MACH's repository; MACH_SOURCE=/path/to/mach-harness then installs that build (not verified).
# MACH_REQUIRE_PROVENANCE=1 refuses a program whose provenance cannot be verified. MACH_REPO=owner/name chooses the
# repository. MACH_STUDIO=skip and MACH_FLOOR=skip skip the two apps. It needs a POSIX shell, curl and Git; no Python.
set -eu

REPO="${MACH_REPO:-swiftj/mach-harness}"
COMMAND="${1:-install}"
[ "$#" -gt 0 ] && shift
ASSET="mach-darwin-arm64"
# The same rule and words as mach (internal/setup/release.go).
RELEASE_WORKFLOW=".github/workflows/release.yml"
NO_GH="GitHub CLI not available"
GH_AUTH_REQUIRED=4
GH_REFUSED="the GitHub CLI could not reach GitHub's attestation service, or was refused by it"
GH_REFUSED_WORDS='HTTP (401|403|407|429|5[0-9][0-9])|not accessible|forbidden|rate limit|dial tcp|no such host|connection (refused|reset|timed out)|i/o timeout|deadline exceeded|network is unreachable|could not resolve|tls handshake|unknown authority|proxy|sandbox|operation not permitted|error connecting'
HERE="$(pwd)"
PROGRAM="$HERE/.factory/bin/mach"

# A Python script at .factory/bin/mach is the installer of MACH 0.38 and earlier: never run, replaced by install.
is_python() {
  [ -f "$1" ] && head -n 1 "$1" 2>/dev/null | grep -q '^#!.*python'
}

# Removing or inspecting needs no download once MACH's program is in the project.
case "$COMMAND" in
  install|scaffold) ;;
  *)
    if [ -x "$PROGRAM" ] && ! is_python "$PROGRAM"; then
      exec "$PROGRAM" "$COMMAND" "$@"
    fi
    ;;
esac

# On a Mac, Git comes with Apple's command line tools; /usr/bin/git exists without them but does not run, so it is
# run here, not just looked up. mach checks it the same way.
if ! git --version >/dev/null 2>&1; then
  echo "MACH needs Git, and Git is not installed on this computer. On a Mac, open Terminal, run  xcode-select --install  and click Install in the window that appears (it installs Apple's command line tools, which include Git); on Linux, install the 'git' package. Then run this again." >&2
  exit 1
fi

WORK=""
cleanup() { if [ -n "$WORK" ]; then rm -rf "$WORK"; fi; }
trap cleanup EXIT
trap 'exit 130' INT TERM

refuse() {
  echo "error: $*" >&2
  echo "Nothing was installed, and the downloaded files were removed." >&2
  exit 2
}

required() {
  case "$(printf '%s' "${MACH_REQUIRE_PROVENANCE:-}" | tr -d '[:space:]' | tr '[:upper:]' '[:lower:]')" in
    1|yes|true|on) return 0 ;;
  esac
  return 1
}

download() {  # $1: URL, $2: file. Only https (a redirect too); curl -f fails on an HTTP error.
  curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 "$1" -o "$2" 2>/dev/null
}

why_not() {  # $1: a URL that could not be downloaded. Prints why in a clause: what GitHub answered, or what curl said.
  code="$(curl -sSL --proto '=https' --proto-redir '=https' -o /dev/null -w '%{http_code}' "$1" 2>"$WORK/why.txt")" || true
  said="$(sed -n 's/^curl: ([0-9]*) //p' "$WORK/why.txt" 2>/dev/null | head -n 1)"
  case "$code" in
    404) printf '%s' "GitHub answered 404, so no such release is published. A release's files appear some minutes after its tag; if it is new, run this again later, or leave MACH_VERSION unset to install the newest published release" ;;
    [1-5][0-9][0-9]) printf '%s' "GitHub answered $code; run this again later" ;;
    *) printf '%s' "the download did not get through${said:+ ($said)}; check the internet connection, and where a sandbox or a firewall limits the network, allow the host named here as well as github.com" ;;
  esac
}

newest_from_page() {  # prints the newest full release's tag, read from where the release page redirects to
  url="$(curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 -o /dev/null -w '%{url_effective}' \
    "https://github.com/$REPO/releases/latest" 2>/dev/null)" || return 1
  case "$url" in
    */releases/tag/v*) printf '%s' "${url##*/releases/tag/}" ;;
    *) return 1 ;;
  esac
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    refuse "neither sha256sum nor shasum is installed, so the download cannot be checked"
  fi
}

if [ -n "${MACH_REF:-}" ]; then
  refuse "MACH_REF is no longer used: a branch has no prebuilt program. Build mach in a checkout of that branch (make mach) and run this again with MACH_SOURCE=<the checkout>"
fi
if [ -n "${MACH_SOURCE:-}" ] && [ -n "${MACH_VERSION:-}" ]; then
  refuse "set only one of MACH_SOURCE and MACH_VERSION"
fi

SYSTEM="$(uname -s 2>/dev/null || echo unknown)"
MACHINE="$(uname -m 2>/dev/null || echo unknown)"

if [ -n "${MACH_SOURCE:-}" ]; then
  # A build in a checkout of MACH's repository, on any machine: apps/mach/bin/mach from `make mach`, or a cross build
  # from `make mach-linux` / `make mach-windows`.
  case "$SYSTEM" in Linux) os=linux ;; Darwin) os=darwin ;; *) os=windows ;; esac
  case "$MACHINE" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) arch="$MACHINE" ;; esac
  BUILT=""
  for candidate in "$MACH_SOURCE/apps/mach/bin/mach" "$MACH_SOURCE/apps/mach/bin/mach-$os-$arch" "$MACH_SOURCE/apps/mach/bin/mach-$os-$arch.exe"; do
    if [ -f "$candidate" ]; then BUILT="$candidate"; break; fi
  done
  [ -n "$BUILT" ] || refuse "$MACH_SOURCE has no built mach in apps/mach/bin; build it there first (make mach, or make mach-linux / make mach-windows)"
  if required; then
    refuse "the program named by MACH_SOURCE could not be verified (a local build has no checksum or build provenance) and MACH_REQUIRE_PROVENANCE=1 requires it, so it was refused"
  fi
  FROM="a local build (MACH_SOURCE)"
  CHECKED="not verified (a local build has no checksum or build provenance)"
  echo "MACH program: $FROM; it was not verified."
  WORK="$(mktemp -d)"
  cp "$BUILT" "$WORK/mach"
else
  if [ "$SYSTEM" != "Darwin" ] || [ "$MACHINE" != "arm64" ]; then
    case "$SYSTEM" in
      MINGW*|MSYS*|CYGWIN*|Windows*) target=mach-windows; built='apps\mach\bin\mach-windows-amd64.exe' ;;
      *) target=mach-linux; built="apps/mach/bin/mach-linux-amd64 (or mach-linux-arm64)" ;;
    esac
    {
      echo "No prebuilt MACH program exists for $SYSTEM $MACHINE: MACH is released for macOS on Apple silicon only."
      echo "To use MACH here, build it from a checkout of MACH's repository (it needs Go):"
      echo "  git clone https://github.com/$REPO mach-harness && cd mach-harness && make $target"
      echo "then, in this project, run the program it built:  <checkout>/$built install"
      echo "or run this script again with MACH_SOURCE=<checkout>."
    } >&2
    exit 1
  fi
  WORK="$(mktemp -d)"
  VERSION="${MACH_VERSION:-}"
  VERSION="${VERSION#v}"
  if [ -z "$VERSION" ]; then
    if download "https://api.github.com/repos/$REPO/releases/latest" "$WORK/latest.json"; then
      VERSION="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$WORK/latest.json" | head -n 1)"
    fi
    if [ -z "$VERSION" ]; then
      # GitHub's API answers only so many unsigned requests an hour from one address, and some networks block it.
      # The release page needs neither: it redirects to the newest release's own address.
      VERSION="$(newest_from_page || true)"
      [ -n "$VERSION" ] || refuse "the newest MACH release of github.com/$REPO could not be found (GitHub's API did not answer, which also happens when its hourly limit for this network is used up, and the release page did not name one); check the internet connection, or set MACH_VERSION, for example MACH_VERSION=0.50.0"
    fi
    VERSION="${VERSION#v}"
  fi
  printf '%s\n' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$' \
    || refuse "'$VERSION' is not a MACH release version (x.y.z, or x.y.z-rc.N for a release candidate)"
  BASE="https://github.com/$REPO/releases/download/v$VERSION"
  FROM="github.com/$REPO release v$VERSION ($ASSET)"
  download "$BASE/SHA256SUMS" "$WORK/SHA256SUMS" \
    || refuse "release v$VERSION was not found, or it has no checksum file (SHA256SUMS): $(why_not "$BASE/SHA256SUMS")"
  EXPECTED="$(awk -v n="$ASSET" '$2 == n || $2 == "*" n { print tolower($1); exit }' "$WORK/SHA256SUMS")"
  # Releases before 0.50.0 have no program: no fallback to anything unchecked.
  [ -n "$EXPECTED" ] || refuse "release v$VERSION does not list $ASSET in its SHA256SUMS, so it has no program this script can install (MACH is one program from 0.50.0; set MACH_VERSION to 0.50.0 or later)"
  download "$BASE/$ASSET" "$WORK/$ASSET" \
    || refuse "release v$VERSION does not have the file $ASSET, or it could not be downloaded; check the internet connection"
  [ "$(sha256 "$WORK/$ASSET")" = "$EXPECTED" ] \
    || refuse "$ASSET does not match the release's published checksum, so it was refused"
  # Build provenance, before the program runs.
  REASON=""
  if command -v gh >/dev/null 2>&1; then
    code=0
    said="$(gh attestation verify "$WORK/$ASSET" --repo "$REPO" --signer-workflow "$REPO/$RELEASE_WORKFLOW" 2>&1)" || code=$?
    if [ "$code" -eq "$GH_AUTH_REQUIRED" ]; then
      REASON="$NO_GH"
    elif [ "$code" -ne 0 ] && printf '%s' "$said" | grep -Eiq "$GH_REFUSED_WORDS"; then
      REASON="$GH_REFUSED"
    elif [ "$code" -ne 0 ]; then
      refuse "$ASSET matched the release's checksum, but its build provenance did not verify (gh attestation verify, $REPO), so it was refused and removed"
    fi
  else
    REASON="$NO_GH"
  fi
  if [ -z "$REASON" ]; then
    CHECKED="checked against the release's checksum and its build provenance was verified with the GitHub CLI (gh attestation verify, $REPO)"
  elif required; then
    refuse "$ASSET: its build provenance could not be verified ($REASON) and MACH_REQUIRE_PROVENANCE=1 requires it, so it was refused"
  else
    CHECKED="checked against the release's checksum; its build provenance was not verified ($REASON)"
  fi
  echo "MACH program: $FROM, $CHECKED."
  mv "$WORK/$ASSET" "$WORK/mach"
  chmod +x "$WORK/mach"
  # It answers as the release it was downloaded as, or it is not put in place.
  SAID="$("$WORK/mach" version 2>/dev/null | head -n 1 || true)"
  [ "$SAID" = "mach $VERSION" ] || refuse "the program downloaded for MACH $VERSION answered '$SAID', not 'mach $VERSION', so it was refused"
fi
chmod +x "$WORK/mach"

case "$COMMAND" in
  install|scaffold|upgrade)
    # Put in place by one rename. A program of MACH's own already there is kept as mach.previous
    # (`.factory/bin/mach upgrade --back` puts it back); MACH 0.38's Python installer is replaced, and the install
    # that follows removes the rest of its Python.
    mkdir -p "$HERE/.factory/bin"
    if [ -f "$PROGRAM" ] && ! is_python "$PROGRAM" && ! cmp -s "$PROGRAM" "$WORK/mach"; then
      mv "$PROGRAM" "$HERE/.factory/bin/mach.previous"
    fi
    cp "$WORK/mach" "$HERE/.factory/bin/mach.new"
    mv "$HERE/.factory/bin/mach.new" "$PROGRAM"
    [ "$COMMAND" = upgrade ] && COMMAND=install
    MACH_INSTALL_SOURCE="$FROM" MACH_INSTALL_CHECKED="$CHECKED" "$PROGRAM" "$COMMAND" "$@"
    ;;
  *)
    # Nothing of MACH's in the project to run it with (an older install): the downloaded program does it from here.
    "$WORK/mach" "$COMMAND" --project "$HERE" "$@"
    ;;
esac
