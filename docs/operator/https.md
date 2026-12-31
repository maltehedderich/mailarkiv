# Set up HTTPS

MailArkiv serves plain HTTP, and browsers stay signed in only over HTTPS or on `localhost`. This page shows how to reach it from other machines, through an SSH tunnel or a reverse proxy such as nginx. You need it unless people use MailArkiv only on the server itself.

The session cookie is marked `Secure`, so browsers keep it only over HTTPS or on `localhost`. Over plain HTTP at any other address, the sign-in page says "This address uses plain HTTP, so the browser won't keep the sign-in."

If the archive is new, [create its first account](accounts.md#create-the-first-account) before you let others reach it. Until then, anyone who opens it can.

MailArkiv doesn't serve HTTPS itself. Choose one:

- **Only on the server:** open `http://localhost:8080` there. From another machine, forward the port over SSH with `ssh -L 8080:127.0.0.1:8080 you@server`, then open `http://localhost:8080` locally.
- **Through a reverse proxy:** the proxy serves HTTPS and passes requests to MailArkiv. Serve MailArkiv at the root of its own host name, such as `https://archive.example.test/`, not under a path like `/mailarkiv/`.

## nginx

```nginx
server {
    listen 443 ssl;
    server_name archive.example.test;

    ssl_certificate     /etc/ssl/archive.example.test/fullchain.pem;
    ssl_certificate_key /etc/ssl/archive.example.test/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;

        client_max_body_size 150m;
        proxy_request_buffering off;
    }
}
```

- `client_max_body_size 150m` lets uploads up to the 150 MB limit through. nginx's default of 1 MiB refuses most messages with attachments. MailArkiv shows such an import as Failed and names the proxy's upload limit as the cause.
- `proxy_request_buffering off` streams each upload to MailArkiv as it arrives, instead of first writing a second copy to nginx's temp directory. The import screen then shows upload progress, then a separate storing state.
- `proxy_http_version 1.1` keeps streaming on for uploads sent in chunks. It's the default from nginx 1.29.7.
- `proxy_set_header Host $host` passes the browser's host name, which the server compares with the `Origin` and `Referer` headers.

Another proxy needs the same things: an upload limit of at least 150,000,000 bytes, uploads streamed rather than buffered, and the original host name passed through.

A proxy that answers with a timeout or a bad-gateway error, for example while MailArkiv is stopped, makes an import end in Unconfirmed.

If the proxy runs on another machine, set `--listen` to an address that only the proxy can reach. Traffic between the proxy and MailArkiv is plain HTTP and carries passwords and mail.
