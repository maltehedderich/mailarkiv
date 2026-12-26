# Build from source

Build MailArkiv yourself to run a version that has no Linux archive, or your own changes. Otherwise, [the container image](container.md) and [the Linux archive](linux-service.md) are ready to run.

Get the source and build it:

```sh
git clone https://github.com/maltehedderich/mailarkiv.git
cd mailarkiv
mise trust
mise install
mise run setup
mise run build
```

`mise run build` stops with an install hint when `musl-gcc` is missing. It writes the two static programs, `bin/mailarkiv` and `bin/mailarkiv-search`. Install both and the unit:

```sh
sudo install -m 0755 bin/mailarkiv bin/mailarkiv-search /usr/local/bin/
sudo install -m 0644 deploy/mailarkiv.service /etc/systemd/system/
```
