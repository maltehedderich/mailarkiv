#!/usr/bin/env bash
# Runs the release image the way docs/operator/container.md tells operators to:
# an account on a fresh data volume and a read-only mounted secret key file, then
# serve with a read-only root file system and no capabilities. Checks that the
# server reports the expected version, loads the key file, starts the search
# program, serves the interface and a sign-in, and stops cleanly on SIGTERM.
# While it serves, it backs the archive up through docker exec, restores the
# backup into a fresh volume under the same restrictions, and signs in on the
# restored archive.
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
restored_name="$name-restored"
restored_volume="$name-restored-data"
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
  if [ "$status" -ne 0 ] && docker container inspect "$restored_name" >/dev/null 2>&1; then
    echo "--- restored server log ---" >&2
    docker logs "$restored_name" >&2 || true
  fi
  docker rm --force "$name" "$restored_name" >/dev/null 2>&1 || true
  docker volume rm --force "$data_volume" "$restored_volume" >/dev/null 2>&1 || true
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

# wait_for_start waits until the container logs that it listens and that
# search is available, and leaves its log in $log.
wait_for_start() {
  local container=$1 deadline=$((SECONDS + 60))
  while :; do
    log=$(docker logs "$container" 2>&1)
    if grep -q '"msg":"listening"' <<<"$log" && grep -q '"msg":"search state","state":"available"' <<<"$log"; then
      return
    fi
    if [ "$(docker container inspect --format '{{.State.Running}}' "$container")" != true ]; then
      fail "$container exited during startup"
    fi
    if [ "$SECONDS" -ge "$deadline" ]; then
      fail "$container didn't log listening and search available within 60 s"
    fi
    sleep 1
  done
}

# sign_in signs in on the server at $1 and answers the HTTP status.
sign_in() {
  curl --silent --output /dev/null --dump-header "$headers_file" --write-out '%{http_code}' \
    --header 'Content-Type: application/json' \
    --data "{\"email\":\"$address\",\"password\":\"$password\"}" \
    "http://$1/api/session"
}

# The search line shows that the search program sits beside the server and
# runs under these restrictions.
wait_for_start "$name"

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
status=$(sign_in "$address_port")
[ "$status" = 204 ] || fail "sign-in answered $status, want 204"

# Read the Secure session cookie from the response headers: curl's cookie jar
# won't send Secure cookies over plain HTTP.
session_cookie=$(tr -d '\r' <"$headers_file" | sed -n 's/^[Ss]et-[Cc]ookie:[[:space:]]*\(__Host-mailarkiv_session=[^;]*\).*/\1/p')
[ -n "$session_cookie" ] || fail "sign-in didn't set the session cookie"
sources=$(curl --silent --fail --header "Cookie: $session_cookie" "http://$address_port/api/sources") ||
  fail "GET /api/sources failed"
grep -qF '"collection":"available"' <<<"$sources" ||
  fail "GET /api/sources didn't report collection available: $sources"

# A backup beside the running server, the way docs/operator/backup.md shows it.
backup_file="$key_dir/backup.tar"
docker exec "$name" /usr/local/bin/mailarkiv backup --data-dir /data --stdout >"$backup_file" ||
  fail "backup --stdout through docker exec failed"
entries=$(tar -tf "$backup_file") || fail "the backup isn't a tar file"
[ "$(head -n 1 <<<"$entries")" = backup-header.json ] || fail "the backup doesn't start with backup-header.json"
[ "$(tail -n 1 <<<"$entries")" = backup-complete.json ] || fail "the backup doesn't end with backup-complete.json"

docker volume create "$restored_volume" >/dev/null
docker run --rm --interactive \
  --mount "type=volume,src=$restored_volume,dst=/data" \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  "$image" restore --data-dir /data --stdin <"$backup_file" >/dev/null ||
  fail "restore --stdin into a fresh volume failed"

docker run --detach --name "$restored_name" \
  --mount "type=volume,src=$restored_volume,dst=/data" \
  --mount "type=bind,src=$key_file,dst=/run/secrets/mailarkiv_key,readonly" \
  --env MAILARKIV_KEY_FILE=/run/secrets/mailarkiv_key \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --publish 127.0.0.1::8080 \
  "$image" >/dev/null
wait_for_start "$restored_name"
restored_port=$(docker port "$restored_name" 8080/tcp)
restored_port=${restored_port%%$'\n'*}
status=$(sign_in "$restored_port")
[ "$status" = 204 ] || fail "sign-in on the restored archive answered $status, want 204"
docker stop "$restored_name" >/dev/null

docker stop "$name" >/dev/null
code=$(docker container inspect --format '{{.State.ExitCode}}' "$name")
[ "$code" = 0 ] || fail "the server exited with $code after SIGTERM, want 0"

echo "Smoke test passed: $image reports $expected_version, collects, searches, serves, backs up, restores, and stops cleanly."
