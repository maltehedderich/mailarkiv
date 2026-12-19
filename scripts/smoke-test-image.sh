#!/usr/bin/env bash
# Runs the release image the way docs/OPERATIONS.md tells operators to: an
# account on a fresh data volume and a read-only mounted secret key file, then
# serve with a read-only root file system and no capabilities. Checks that the
# server reports the expected version, loads the key file, starts the search
# program, serves the interface and a sign-in, and stops cleanly on SIGTERM.
#
# Usage: scripts/smoke-test-image.sh IMAGE EXPECTED_VERSION
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 IMAGE EXPECTED_VERSION" >&2
  exit 2
fi
image=$1
expected_version=$2

name="mailarkiv-smoke-$$"
data_volume="$name-data"
key_dir=$(mktemp -d)
chmod 0700 "$key_dir"
key_file="$key_dir/mailarkiv.key"
headers_file="$key_dir/headers"
address="smoke@example.com"
password="smoke-test-password"

cleanup() {
  local status=$?
  if [ "$status" -ne 0 ] && docker container inspect "$name" >/dev/null 2>&1; then
    echo "--- server log ---" >&2
    docker logs "$name" >&2 || true
  fi
  docker rm --force "$name" >/dev/null 2>&1 || true
  docker volume rm --force "$data_volume" >/dev/null 2>&1 || true
  rm -rf "$key_dir"
  exit "$status"
}
trap cleanup EXIT

fail() {
  echo "smoke test failed: $*" >&2
  exit 1
}

# A release test names the pushed image by digest, so it may not be here yet.
docker image inspect "$image" >/dev/null 2>&1 || docker pull --quiet "$image" >/dev/null

user=$(docker image inspect --format '{{.Config.User}}' "$image")
case "$user" in
  "" | root | root:* | 0 | 0:*) fail "the image runs as root (User is \"$user\")" ;;
esac

docker volume create "$data_volume" >/dev/null

printf '%s\n' "$password" | docker run --rm --interactive \
  --mount "type=volume,src=$data_volume,dst=/data" "$image" \
  account create --data-dir /data "$address" >/dev/null ||
  fail "account create was refused"

# Write the key into a 0700 temp directory; mode 0444 lets container user 65532
# read the single-file bind mount without sudo on Linux runners.
docker run --rm "$image" key create --stdout >"$key_file" ||
  fail "key create --stdout was refused"
chmod 0444 "$key_file"

docker run --detach --name "$name" \
  --mount "type=volume,src=$data_volume,dst=/data" \
  --mount "type=bind,src=$key_file,dst=/run/secrets/mailarkiv_key,readonly" \
  --env MAILARKIV_KEY_FILE=/run/secrets/mailarkiv_key \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --publish 127.0.0.1::8080 \
  "$image" >/dev/null

# The search line shows that the search program sits beside the server and
# runs under these restrictions.
deadline=$((SECONDS + 60))
while :; do
  log=$(docker logs "$name" 2>&1)
  if grep -q '"msg":"listening"' <<<"$log" && grep -q '"msg":"search state","state":"available"' <<<"$log"; then
    break
  fi
  if [ "$(docker container inspect --format '{{.State.Running}}' "$name")" != true ]; then
    fail "the server exited during startup"
  fi
  if [ "$SECONDS" -ge "$deadline" ]; then
    fail "the server didn't log listening and search available within 60 s"
  fi
  sleep 1
done

listening=$(grep '"msg":"listening"' <<<"$log")
grep -qF "\"version\":\"$expected_version\"" <<<"$listening" ||
  fail "the server doesn't report version $expected_version"
if grep -q '"msg":"collection unavailable"\|"msg":"startup failed"' <<<"$log"; then
  fail "the server logged a startup problem"
fi

address_port=$(docker port "$name" 8080/tcp)
address_port=${address_port%%$'\n'*}
status=$(curl --silent --output /dev/null --write-out '%{http_code}' "http://$address_port/")
[ "$status" = 200 ] || fail "GET / answered $status, want 200"
status=$(curl --silent --output /dev/null --dump-header "$headers_file" --write-out '%{http_code}' \
  --header 'Content-Type: application/json' \
  --data "{\"email\":\"$address\",\"password\":\"$password\"}" \
  "http://$address_port/api/session")
[ "$status" = 204 ] || fail "sign-in answered $status, want 204"

# Read the Secure session cookie from the response headers: curl's cookie jar
# won't send Secure cookies over plain HTTP.
session_cookie=$(tr -d '\r' <"$headers_file" | sed -n 's/^[Ss]et-[Cc]ookie:[[:space:]]*\(__Host-mailarkiv_session=[^;]*\).*/\1/p')
[ -n "$session_cookie" ] || fail "sign-in didn't set the session cookie"
sources=$(curl --silent --fail --header "Cookie: $session_cookie" "http://$address_port/api/sources") ||
  fail "GET /api/sources failed"
grep -qF '"collection":"available"' <<<"$sources" ||
  fail "GET /api/sources didn't report collection available: $sources"

docker stop "$name" >/dev/null
code=$(docker container inspect --format '{{.State.ExitCode}}' "$name")
[ "$code" = 0 ] || fail "the server exited with $code after SIGTERM, want 0"

echo "Smoke test passed: $image reports $expected_version, collects, searches, serves, and stops cleanly."
