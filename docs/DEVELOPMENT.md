# Local development

## Prerequisites

Install [mise](https://mise.jdx.dev). On Linux, also install `musl-tools`, `unzip`, `libarchive-tools`, and `strace`. Then install the project tools and dependencies:

```sh
mise trust
mise install
mise run setup
mise run e2e:setup
mise run hooks:setup
```

Run `mise run check` to execute every check CI gates on, except the container image. CI skips all but `docs:check` for a pull request that changes only Markdown in `docs/`, `specs/`, or the top folder, unless it changes a page in `docs/operator/` or deletes or renames a file. `mise tasks` lists all tasks, and [AGENTS.md](../AGENTS.md) says which checks a change needs.

A browser test that fails leaves a trace of the page, its requests, and its console in `frontend/test-results/`. For a failed CI run, download the `e2e-traces` artifact, which GitHub keeps for 7 days. Open a trace from `frontend/` with `bunx playwright show-trace <trace.zip>`.

MailArkiv runs on Linux and is developed on macOS. Tests that need Linux run only there, so on a Mac they count as not run until CI passes ([ADR 0010](adr/0010-platforms.md)).

## Run locally

Start the server and the frontend dev server:

```sh
mise run dev
```

Open `http://localhost:5173`, and create the administrator account there the first time. `mise run dev:account EMAIL` adds another. Local data lives in `.data/dev`, and `mise run dev` creates `.data/mailarkiv.key` on first run.

## Preview the operator guide

`docs/site/` turns the pages in `docs/operator/` into a static website ([ADR 0023](adr/0023-docs-site.md)). To see your changes as you write, run:

```sh
mise run docs:dev
```

Open `http://localhost:5173`. The dev server has no search and doesn't check links between pages. `mise run docs:build` does check them, and stops at a broken one. `mise run docs:preview` builds the site and serves the result, with search, at `http://localhost:4173`. [The site's README](site/README.md) says how to publish it.

`mise run docs:check` compares the pages with the code and checks the links in all Markdown. [How to maintain the docs](AGENTS.md) says how to write a page.

## Git hooks

`mise run hooks:setup` installs hooks that format and check staged files before a commit, and run `lint` and `typecheck` before a push ([ADR 0013](adr/0013-git-hooks-with-prek.md)). CI doesn't run them. `git commit --no-verify` skips the commit hooks, and `SKIP=lint git push` skips the push check.

## Tasks outside `check`

| Task | What it does | Needs |
| ---- | ------------ | ----- |
| `mise run image:build` | Builds the release image as `mailarkiv:dev` | Docker |
| `mise run image:test [image]` | Runs that image, or the one given, the way the operator guide does | Docker and curl |
| `mise run postfix:test [messages]` | Delivers mail from a real Postfix to `mailarkiv:dev`, then stops MailArkiv, queues 200 messages, or the number given, and checks that all of them arrive after a start | Docker and curl |
| `mise run sizing` | [Measures search](research/search-sizing/README.md) with 5,000,000 synthetic messages | A host with 4 cores and 8 GiB of memory, about 80 GB of disk, and most of a day |
| `mise run sizing:recovery` | Times an integrity check, a backup, and a restore of the archive that `sizing` left | The same host, with about 120 GB free beside that archive |

`MAILARKIV_VERSION` sets the version that `image:build` gives the image and `image:test` expects.

## Local IMAP source (Dovecot)

Use a local [Dovecot 2.4.2](https://github.com/dovecot/documentation/blob/2.4.2/docs/installation/docker.md) container to test IMAP collection against a real server with synthetic mail. This needs Docker and OpenSSL 3 or later, with loopback ports `143` and `993` free.

Everything below writes under `.data/`, which Git ignores.

### 1. Create a local CA and server certificate

Both expire after 30 days. Keys are unencrypted and for local testing only.

```sh
mkdir -p .data/dovecot .data/fixtures
chmod 700 .data

openssl req -x509 -newkey rsa:2048 -nodes -days 30 \
  -keyout .data/ca.key -out .data/ca.pem \
  -subj '/CN=MailArkiv test CA' \
  -addext 'basicConstraints=critical,CA:TRUE,pathlen:0' \
  -addext 'keyUsage=critical,keyCertSign,cRLSign'

openssl req -x509 -newkey rsa:2048 -nodes -days 30 \
  -CA .data/ca.pem -CAkey .data/ca.key \
  -keyout .data/localhost.key -out .data/localhost.pem \
  -subj '/CN=localhost' \
  -addext 'basicConstraints=critical,CA:FALSE' \
  -addext 'extendedKeyUsage=serverAuth' \
  -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1,IP:::1'

openssl verify -CAfile .data/ca.pem -verify_hostname localhost .data/localhost.pem
```

### 2. Start Dovecot

Create one mailbox user, `test@example.test`, with a generated password, and start the container on loopback ports `143` (STARTTLS) and `993` (TLS):

```sh
openssl rand -hex 16 > .data/dovecot-password
printf 'test@example.test:{PLAIN}%s:1000:1000::/srv/vmail/test@example.test::\n' \
  "$(cat .data/dovecot-password)" > .data/dovecot/users

cat > .data/dovecot/local.conf <<'EOF'
protocols = imap
ssl = required
ssl_server {
  cert_file = /etc/dovecot/ssl/tls.crt
  key_file = /etc/dovecot/ssl/tls.key
}
auth_mechanisms = plain login
auth_verbose = yes
auth_verbose_passwords = no
passdb passwd-file {
  passwd_file_path = /etc/dovecot/conf.d/users
}
userdb passwd-file {
  passwd_file_path = /etc/dovecot/conf.d/users
}
namespace inbox {
  inbox = yes
  separator = /
}
EOF

chmod 755 .data/dovecot
chmod 644 .data/dovecot/local.conf .data/dovecot/users

docker run -d --name mailarkiv-dovecot --user 0:0 \
  -p 127.0.0.1:143:31143 -p 127.0.0.1:993:31993 \
  --mount "type=bind,src=$PWD/.data/dovecot,dst=/etc/dovecot/conf.d,readonly" \
  --mount "type=bind,src=$PWD/.data/localhost.pem,dst=/etc/dovecot/ssl/tls.crt,readonly" \
  --mount "type=bind,src=$PWD/.data/localhost.key,dst=/etc/dovecot/ssl/tls.key,readonly" \
  --mount type=volume,src=mailarkiv-dovecot-mail,dst=/srv/vmail \
  dovecot/dovecot:2.4.2
```

Verify both TLS modes:

```sh
openssl s_client -connect 127.0.0.1:993 -servername localhost \
  -CAfile .data/ca.pem -verify_hostname localhost -verify_return_error </dev/null
openssl s_client -starttls imap -connect 127.0.0.1:143 -servername localhost \
  -CAfile .data/ca.pem -verify_hostname localhost -verify_return_error </dev/null
```

Both commands should end with `Verify return code: 0 (ok)`.

### 3. Seed synthetic mail

Create `INBOX` and `Entwürfe`, then save synthetic messages into them:

```sh
docker exec mailarkiv-dovecot doveadm mailbox create \
  -u test@example.test -s INBOX 'Entwürfe'

folder=INBOX prefix=inbox count=50
for i in $(seq 1 "$count"); do
  printf '%s\r\n' \
    'From: Sender <sender@example.test>' \
    'To: Test User <test@example.test>' \
    'Date: Fri, 13 Nov 2026 12:00:00 +0000' \
    "Message-ID: <$prefix-$i@mailarkiv.example.test>" \
    "Subject: Synthetic $prefix message $i" \
    'MIME-Version: 1.0' \
    'Content-Type: text/plain; charset=us-ascii' \
    '' \
    "Synthetic message $i for $prefix." \
    | tee ".data/fixtures/$prefix.eml" \
    | docker exec -i mailarkiv-dovecot doveadm save -u test@example.test -m "$folder"
done
```

Run the loop again with `folder='Entwürfe' prefix=drafts count=10` to seed a second folder. Use a new `prefix` for each batch so messages don't deduplicate against earlier ones.

### 4. Connect from MailArkiv

When `.data/ca.pem` exists, `mise run dev` sets `SSL_CERT_FILE` to it so MailArkiv trusts the test CA. An existing `SSL_CERT_FILE` takes precedence. Restart `mise run dev` after creating or replacing `.data/ca.pem`.

In **Sources**, press **Add a mailbox**, choose **IMAP mailbox** if a menu opens, and enter:

| Field               | Value                                    |
| ------------------- | ---------------------------------------- |
| Server              | `localhost`                              |
| Connection security | TLS on port `993` (or STARTTLS on `143`) |
| User name           | `test@example.test`                      |
| Password            | Output of `cat .data/dovecot-password`   |

### Clean up

Remove the Dovecot container, its mail volume, and the temporary files while keeping `.data/dev` and `.data/mailarkiv.key`:

```sh
docker rm -f mailarkiv-dovecot
docker volume rm mailarkiv-dovecot-mail
rm -rf .data/dovecot .data/dovecot-password .data/fixtures \
  .data/ca.pem .data/ca.key .data/localhost.pem .data/localhost.key
```

## Local stand-in for Google

This stand-in has a sign-in page and one mailbox with synthetic mail, so you can add a Google mailbox without a Google account. Only a build with `-tags faults` can use it. The search program has to sit beside that build.

```sh
mise run build
mise run search:build:faults
go build -tags faults -o bin/faults/mailarkiv ./cmd/mailarkiv
go build -o bin/googletestserver ./internal/testkit/googletest/cmd/googletestserver

mkdir -p .data
bin/googletestserver --ca-out .data/google-ca.pem --user ben@example.test \
  --client-id 1234.apps.googleusercontent.com --client-secret synthetic-secret --messages 5
```

It prints one line with two addresses, and runs until you stop it. In a second terminal, set that line in place of `LINE`:

```sh
[ -e .data/google.key ] || bin/mailarkiv key create --data-dir .data/google .data/google.key
bin/mailarkiv account create --data-dir .data/google admin@example.test

MAILARKIV_TEST_GOOGLE=LINE SSL_CERT_FILE=.data/google-ca.pem \
  bin/faults/mailarkiv serve --data-dir .data/google --key-file .data/google.key
```

Open `http://localhost:8080`, and enter the client ID and secret from above in **Sources**, under **Add a Google mailbox**, or **Add a mailbox → Google mailbox** once there is a source. To end the access, send a `POST` to `/withdraw` at the first address in the line. To clean up, delete `.data/google`, `.data/google.key`, and `.data/google-ca.pem`.
