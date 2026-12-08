#!/bin/sh
# Verify the release pin on each submission. No interpreter startup or network
# download is needed for the common POSIX path. Windows uses the Node launcher.
set -uf
slug=${1:-}
operation=${2:-native-hook}
case "$operation" in native-hook|native-complete) ;; *) exit 2 ;; esac
case "$slug" in codex) root=${PLUGIN_ROOT:-} ;; claude-code) root=${CLAUDE_PLUGIN_ROOT:-} ;; *) exit 2 ;; esac
fail() {
  if [ "$operation" = native-complete ]; then
    echo '{}'
    exit 0
  fi
  echo '{"decision":"block","reason":"Harness Router could not verify its installed binary. Run harness-router setup and retry."}'
  exit 0
}
node_launcher() {
  command -v node >/dev/null 2>&1 && [ -r "$root/adapters/native-hook.cjs" ] || fail
  if [ "$operation" = native-complete ]; then
    node "$root/adapters/native-hook.cjs" "$slug" "$operation" >/dev/null 2>&1
    echo '{}'
    exit 0
  fi
  exec node "$root/adapters/native-hook.cjs" "$slug" "$operation"
}
[ -n "$root" ] || fail
if [ "${HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE_HARNESS:-}" = "$slug" ] && {
  { [ "$operation" = native-hook ] && [ "${HARNESS_ROUTER_WRAPPER_HOOK_ACTIVE:-}" = 1 ]; } ||
  { [ "$operation" = native-complete ] && [ "${HARNESS_ROUTER_WRAPPER_COMPLETIONS:-}" = 1 ]; }
}; then
  echo '{}'
  exit 0
fi
# Bash, including macOS /bin/sh, supplies MACHTYPE without a subprocess.
case "${MACHTYPE:-}" in
  arm64-apple-*|aarch64-apple-*) target=darwin-arm64 ;;
  x86_64-apple-*) target=darwin-amd64 ;;
  aarch64-*-linux*|arm64-*-linux*) target=linux-arm64 ;;
  x86_64-*-linux*) target=linux-amd64 ;;
  *) case "$(uname -sm)" in
       'Darwin arm64') target=darwin-arm64 ;; 'Darwin x86_64') target=darwin-amd64 ;;
       'Linux aarch64'|'Linux arm64') target=linux-arm64 ;; 'Linux x86_64') target=linux-amd64 ;;
       *) node_launcher ;;
     esac ;;
esac
# The generated manifest is a flat object. Read its one exact, quoted pin
# with shell builtins so the hot path launches only the digest utility.
manifest=
while IFS= read -r part || [ -n "$part" ]; do
  manifest=$manifest$part
  [ "${#manifest}" -le 8192 ] || fail
done < "$root/vendor/checksums.json" || fail
field=\"$target\"
case "$manifest" in *"$field"*) rest=${manifest#*"$field"} ;; *) fail ;; esac
case "$rest" in *"$field"*) fail ;; esac
rest=${rest#"${rest%%[![:space:]]*}"}
case "$rest" in :*) rest=${rest#?} ;; *) fail ;; esac
rest=${rest#"${rest%%[![:space:]]*}"}
case "$rest" in \"*\"*) rest=${rest#?}; pin=${rest%%\"*} ;; *) fail ;; esac
case "$pin" in *[!0-9a-f]*) fail ;; esac
[ "${#pin}" -eq 64 ] || fail
state=${HARNESS_ROUTER_HOME:-"$HOME/.harness-router"}
for bin in "$root/bin/$target/harness-router" "$state/bin/$target/$pin/harness-router"; do
  [ -f "$bin" ] && [ -x "$bin" ] || continue
  if [ -x /usr/bin/openssl ]; then
    hash=$(/usr/bin/openssl dgst -sha256 < "$bin" 2>/dev/null) || continue
    hash=${hash##* }
  elif command -v sha256sum >/dev/null 2>&1; then
    hash=$(sha256sum < "$bin") || continue
    hash=${hash%% *}
  else
    node_launcher
  fi
  if [ "$hash" = "$pin" ]; then
    HARNESS_ROUTER_WRAPPER_PIN=$pin
    export HARNESS_ROUTER_WRAPPER_PIN
    if [ "$operation" = native-complete ]; then
      "$bin" native-complete --harness "$slug" >/dev/null 2>&1
      echo '{}'
      exit 0
    fi
    exec "$bin" native-hook --harness "$slug"
  fi
done
fail
