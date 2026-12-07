#!/bin/sh
# Print the verified, persistent executable path. Diagnostics go to stderr.
set -eu
umask 077
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
state=${HARNESS_ROUTER_HOME:-"$HOME/.harness-router"}
die() { printf '%s\n' "$*" >&2; exit 1; }
case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  MINGW*|MSYS*|CYGWIN*) os=windows ;;
  *) die "Unsupported OS: $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "Unsupported architecture: $(uname -m)" ;;
esac
target="$os-$arch"
name=harness-router
suffix=""
if [ "$os" = windows ]; then suffix=".exe"; name="$name.exe"; fi
digest() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum < "$1" | awk '{print $1}'
  else shasum -a 256 < "$1" | awk '{print $1}'; fi
}
cache="$state/bin/$target"
mkdir -p "$cache"
cache=$(CDPATH='' cd -- "$cache" && pwd -P)
work=$(mktemp -d "$cache/.bootstrap.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
binary="$work/$name"
build() {
  command -v go >/dev/null 2>&1 || die "Install Go 1.23+ or use the bundle for $target."
  (cd "$1" && GOWORK=off CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$binary" ./cmd/harness-router)
}
# Only GitHub's canonical release URL can enter the authenticated path.
# gh downloads its own release asset via the GitHub API and its signed redirect.
github_download() (
  set +x
  case "$1" in https://github.com/*) ;; *) return 1 ;; esac
  path=${1#https://github.com/}
  owner=${path%%/*}
  rest=${path#*/}
  repo=${rest%%/*}
  tag=${rest#*/releases/download/}
  [ "$1" = "https://github.com/$owner/$repo/releases/download/$tag" ] || return 1
  case "$owner" in ''|-*|*[!a-zA-Z0-9-]*) return 1 ;; esac
  case "$repo" in ''|.|..|*[!a-zA-Z0-9_.-]*) return 1 ;; esac
  case "$tag" in ''|.|..|*[!a-zA-Z0-9._+/-]*) return 1 ;; esac
  command -v gh >/dev/null 2>&1 || return 1
  # An explicitly supplied token wins. Otherwise prefer the owner's saved login
  # on multi-account machines; gh can also use the active collaborator account.
  if [ -z "${GH_TOKEN:-}${GITHUB_TOKEN:-}" ]; then
    saved=$(gh auth token --hostname github.com --user "$owner" 2>/dev/null) || saved=
    if [ -n "$saved" ]; then export GH_TOKEN="$saved"; fi
  fi
  GH_PROMPT_DISABLED=1 gh release download --repo "github.com/$owner/$repo" \
    --pattern "$2" --output "$binary" -- "$tag" >/dev/null 2>&1
)
bundled="$root/bin/$target/$name"
release="$root/vendor/release-url.txt"
if [ -d "$root/bin/$target" ] || [ -f "$release" ]; then
  # Pins form a flat map of platform names to hex digests.
  expected=$(tr -d '[:space:]' < "$root/vendor/checksums.json" | tr ',' '\n' | awk -F'"' -v key="$target" '$2 == key {print $4}')
  [ "${#expected}" -eq 64 ] || die "Missing or ambiguous SHA-256 pin for $target."
  case "$expected" in *[!a-f0-9]*) die "Invalid SHA-256 pin for $target." ;; esac
  if [ ! -f "$bundled" ]; then bundled="$root/bin/$target/$expected/$name"; fi
  if [ ! -f "$bundled" ] && [ ! -f "$release" ]; then die "Missing pinned executable for $target."; fi
  dest="$cache/$expected/$name"
  if [ -x "$dest" ] && [ "$(digest "$dest")" = "$expected" ]; then printf '%s\n' "$dest"; exit 0; fi
  if [ -f "$bundled" ]; then cp "$bundled" "$binary"; else
    base=$(cat "$release")
    base=${HARNESS_ROUTER_RELEASE_BASE_URL:-"$base"}
    [ -n "$base" ] || die "Set HARNESS_ROUTER_RELEASE_BASE_URL to the HTTPS directory serving these pinned binaries."
    case "$base" in https://*) ;; *) die "A vendored release requires a pinned HTTPS base URL." ;; esac
    base=${base%/}
    asset="harness-router-$target$suffix"
    if ! github_download "$base" "$asset"; then
      # Disable implicit curl settings. Mirrors and redirects receive no gh credential.
      curl -q --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
        --connect-timeout 15 --max-time 300 --output "$binary" "$base/$asset" || \
        die "Unable to download $asset. For a private GitHub release, sign in to gh with repository read access."
    fi
  fi
  [ "$(digest "$binary")" = "$expected" ] || die "SHA-256 mismatch for $target."
elif [ -f "$root/vendor/source.commit" ]; then
  commit=$(cat "$root/vendor/source.commit")
  case "$commit" in *[!a-f0-9]*|'') die "Invalid submodule commit pin." ;; esac
  [ "${#commit}" -eq 40 ] || [ "${#commit}" -eq 64 ] || die "Use a full submodule commit hash."
  src="$root/vendor/source"
  [ "$(git -C "$src" rev-parse HEAD)" = "$commit" ] || die "Initialize vendor/source at the pinned commit."
  # Build the committed snapshot, excluding ignored files and working-tree edits.
  git -C "$src" archive --output="$work/source.tar" "$commit"
  mkdir "$work/source"
  tar -xf "$work/source.tar" -C "$work/source"
  src="$work/source"
  if [ -f "$src/plugins/harness-router/go.mod" ]; then src="$src/plugins/harness-router"; fi
  build "$src"
  expected=$(digest "$binary")
elif [ -f "$root/go.mod" ]; then
  build "$root"
  expected=$(digest "$binary")
else
  die "Package has no binary for $target, source tree, pinned release URL or pinned submodule."
fi
dest="$cache/$expected/$name"
if [ -x "$dest" ] && [ "$(digest "$dest")" = "$expected" ]; then printf '%s\n' "$dest"; exit 0; fi
mkdir -p "$(dirname -- "$dest")"
chmod 700 "$binary"
mv -f "$binary" "$dest"
if ! "$dest" version >/dev/null; then
  rm -f "$dest"
  die "Verified executable could not run on $target."
fi
printf '%s\n' "$dest"
