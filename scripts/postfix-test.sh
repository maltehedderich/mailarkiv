#!/usr/bin/env bash
# Delivers mail from a real Postfix to the release image, both on one Docker
# network, with the settings that docs/OPERATIONS.md gives for Postfix. Checks
# that a copy arrives byte for byte below the headers Postfix adds. Then stops
# MailArkiv, lets messages pile up in Postfix's queue, starts it again, and
# checks that all of them arrive, each once.
#
# Usage: scripts/postfix-test.sh IMAGE MESSAGES
set -euo pipefail

if [ $# -ne 2 ] || ! [[ $2 =~ ^[1-9][0-9]{0,5}$ ]]; then
  echo "usage: $0 IMAGE MESSAGES" >&2
  exit 2
fi
image=$1
messages=$2

# How long the backlog may take, in seconds.
backlog_limit=3600

name="mailarkiv-postfix-$$"
archive="$name-archive"
postfix="$name-postfix"
postfix_image="mailarkiv-postfix-test"
# A documentation network, which no host uses. Fixed addresses, because a
# container's name stops resolving while it is stopped, and Postfix gives up on
# a message whose host doesn't exist.
subnet="192.0.2.0/24"
archive_ip="192.0.2.20"
postfix_ip="192.0.2.10"
work_dir=$(mktemp -d)
address="postfix-test@example.com"
password="postfix-test-password"

cleanup() {
  local status=$?
  if [ "$status" -ne 0 ]; then
    for container in "$archive" "$postfix"; do
      if docker container inspect "$container" >/dev/null 2>&1; then
        echo "--- last lines of $container ---" >&2
        docker logs --tail 40 "$container" >&2 || true
      fi
    done
  fi
  docker rm --force "$archive" "$postfix" >/dev/null 2>&1 || true
  docker volume rm --force "$archive" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
  rm -rf "$work_dir"
  exit "$status"
}
trap cleanup EXIT

fail() {
  echo "postfix test failed: $*" >&2
  exit 1
}

# wait_until runs a command every second until it succeeds, for at most $1
# seconds. $2 says what it waits for.
wait_until() {
  local limit=$1 what=$2 deadline=$((SECONDS + $1))
  shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$deadline" ] || fail "$what took longer than $limit s"
    sleep 1
  done
}

# The base image is the one that Dockerfile pins, so both are updated together.
base=$(sed -n 's/^FROM \(ubuntu:[^ ]*\) AS base$/\1/p' "$(dirname "$0")/../Dockerfile")
[ -n "$base" ] || fail "Dockerfile names no ubuntu base image"
docker build --quiet --tag "$postfix_image" - >/dev/null <<EOF
FROM $base
RUN apt-get update \\
    && DEBIAN_FRONTEND=noninteractive apt-get install --yes --no-install-recommends postfix \\
    && rm -rf /var/lib/apt/lists/*
# The container has one process tree, and its log is the container's.
RUN postconf -F '*/*/chroot = n' && postconf -e maillog_file=/dev/stdout
CMD ["postfix", "start-fg"]
EOF

docker network create --subnet "$subnet" "$name" >/dev/null
docker volume create "$archive" >/dev/null
printf '%s\n' "$password" | docker run --rm --interactive \
  --mount "type=volume,src=$archive,dst=/data" "$image" \
  account create --data-dir /data "$address" >/dev/null ||
  fail "account create was refused"
docker run --detach --name "$archive" --network "$name" --ip "$archive_ip" \
  --mount "type=volume,src=$archive,dst=/data" \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --publish 127.0.0.1::8080 \
  "$image" serve --data-dir /data --listen :8080 --smtp-listen :2525 >/dev/null

# connect finds the server's port, which changes with each start, and succeeds
# once the server answers.
connect() {
  base_url="http://$(docker port "$archive" 8080/tcp | head -n 1)"
  curl --silent --output /dev/null "$base_url/"
}

# api calls the API with the session, and prints the answer.
api() {
  local method=$1 path=$2
  shift 2
  curl --silent --show-error --fail --request "$method" --header "Cookie: $session_cookie" "$@" "$base_url$path"
}

# number prints the value of the first field $1 in the JSON on standard input.
number() {
  sed -n "s/^[^{]*{.*\"$1\":\([0-9][0-9]*\).*/\1/p" | head -n 1
}

wait_until 60 "starting MailArkiv" connect

# curl's cookie jar won't send a Secure cookie over plain HTTP.
session_cookie=$(curl --silent --show-error --fail --output /dev/null --dump-header - \
  --header 'Content-Type: application/json' \
  --data "{\"email\":\"$address\",\"password\":\"$password\"}" "$base_url/api/session" |
  tr -d '\r' | sed -n 's/^[Ss]et-[Cc]ookie: *\(__Host-mailarkiv_session=[^;]*\).*/\1/p')
[ -n "$session_cookie" ] || fail "sign-in didn't set the session cookie"

added=$(api POST /api/sources/smtp --header 'Content-Type: application/json' \
  --data "{\"name\":\"Postfix\",\"networks\":[\"$subnet\"]}") || fail "adding the source failed"
source_id=$(number id <<<"$added")
source_address=$(sed -n 's/.*"address":"\([a-z0-9]*\)".*/\1/p' <<<"$added")
[ -n "$source_id" ] && [ -n "$source_address" ] || fail "the new source has no ID or address: $added"

# The first three settings are the guide's. The rest keeps the messages'
# own recipient, at example.test, inside the container.
docker run --detach --name "$postfix" --network "$name" --ip "$postfix_ip" "$postfix_image" \
  bash -c 'postconf -e "$@" && exec postfix start-fg' bash \
  "always_bcc = $source_address@archive.example.test" \
  "transport_maps = inline:{ { archive.example.test = smtp:[$archive_ip]:2525 }, { example.test = discard: } }" \
  "smtp_tls_security_level = may" \
  "myhostname = mail.example.test" \
  "mydestination =" \
  "inet_protocols = ipv4" >/dev/null
postfix_runs() { docker exec "$postfix" postfix status >/dev/null 2>&1; }
wait_until 60 "starting Postfix" postfix_runs

# archived prints how many different messages the source has delivered.
archived() {
  api GET "/api/sources/smtp/$source_id" | number archived
}

# listed prints how many messages the archive holds.
listed() {
  api GET /api/messages | sed -n 's/.*"total":\([0-9][0-9]*\).*/\1/p'
}

has_archived() { [ "$(archived)" = "$1" ]; }

# has_waiting succeeds once Postfix holds $1 messages, each put off until a
# later try.
has_waiting() {
  local queue
  queue=$(docker exec "$postfix" postqueue -j) || return 1
  [ "$(grep -c . <<<"$queue")" = "$1" ] && [ "$(grep -c '"queue_name": "deferred"' <<<"$queue")" = "$1" ]
}

# One message, with what a careless relay would change: 8-bit text, dots at
# line starts, a dot alone on a line, and spaces at a line's end.
printf '%s\n' \
  'From: Anna <anna@example.test>' \
  'To: Ben <ben@example.test>' \
  'Date: Fri, 25 Dec 2026 09:00:00 +0000' \
  'Message-ID: <first@example.test>' \
  'Subject: First message' \
  'MIME-Version: 1.0' \
  'Content-Type: text/plain; charset=utf-8' \
  'Content-Transfer-Encoding: 8bit' \
  '' \
  'Grüße aus dem Büro' \
  '.' \
  '..two dots' \
  '.hidden' \
  'spaces at the end   ' \
  '' \
  'The last line.' >"$work_dir/first.eml"
docker exec --interactive "$postfix" sendmail -i -f anna@example.test ben@example.test <"$work_dir/first.eml"
wait_until 60 "the first message" has_archived 1

# SMTP ends each line with CR LF, whatever the file given to Postfix has.
sed $'s/$/\r/' "$work_dir/first.eml" >"$work_dir/sent.eml"
message_id=$(api GET /api/messages | sed -n 's/.*"items":\[{"id":\([0-9][0-9]*\).*/\1/p')
api GET "/api/messages/$message_id/original" >"$work_dir/archived.eml" || fail "the download failed"
tail -c "$(wc -c <"$work_dir/sent.eml" | tr -d ' ')" "$work_dir/archived.eml" | cmp - "$work_dir/sent.eml" ||
  fail "the archived message doesn't end with the bytes given to Postfix"
grep -q '^Received: ' "$work_dir/archived.eml" || fail "the archived message has no header from Postfix"
echo "One message arrived with the bytes that were given to Postfix."

docker stop "$archive" >/dev/null
echo "MailArkiv is stopped. Giving Postfix $messages messages."
docker exec --interactive "$postfix" bash -s "$messages" <<'EOF'
set -euo pipefail
for ((n = 1; n <= $1; n++)); do
  printf '%s\n' \
    'From: Anna <anna@example.test>' \
    'To: Ben <ben@example.test>' \
    'Date: Fri, 25 Dec 2026 10:00:00 +0000' \
    "Message-ID: <backlog-$n@example.test>" \
    "Subject: Backlog message $n" \
    '' \
    "Message $n of $1." | sendmail -i -f anna@example.test ben@example.test
done
EOF
# A try that is still under way fails after the start below, and Postfix then
# holds back the whole queue for 5 minutes. So wait until none is.
wait_until 600 "queueing the messages" has_waiting "$messages"

docker start "$archive" >/dev/null
wait_until 60 "starting MailArkiv again" connect
started=$SECONDS
docker exec "$postfix" postqueue -f
wait_until "$backlog_limit" "delivering the backlog" has_archived $((messages + 1))
took=$((SECONDS - started))
wait_until 60 "emptying Postfix's queue" has_waiting 0
# Every message differs, so the count shows that each is there, and once.
total=$(listed)
[ "$total" = $((messages + 1)) ] || fail "the archive holds $total messages, want $((messages + 1))"

echo "Postfix test passed: $messages queued messages arrived within $took s, each once, and the queue is empty."
