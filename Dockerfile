# syntax=docker/dockerfile:1
# check=error=true

# The release image: the server and the search program on distroless, run as
# uid 65532. The build stages run the same mise tasks as development, with the
# tool versions mise.lock pins. See docs/adr/0014-container-image-and-calendar-versions.md.

FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391 AS base
COPY --from=ghcr.io/jdx/mise:2026.11.14@sha256:7178a0bc7eb30d5090f81237fc0a7830f57e52126b9d8df656e24547437a1e53 /usr/local/bin/mise /usr/local/bin/mise
RUN apt-get update \
    && apt-get install --yes --no-install-recommends ca-certificates curl unzip xz-utils \
    && rm -rf /var/lib/apt/lists/*
# Without auto-install, `mise run` never fetches the lint and audit tools that
# mise.toml also lists.
ENV MISE_TRUSTED_CONFIG_PATHS=/src \
    MISE_AUTO_INSTALL=false
WORKDIR /src
COPY mise.toml mise.lock ./

# Only a change under mailarkiv-search/ rebuilds the slow release build.
# musl-gcc builds mimalloc's C code into the static binary.
FROM base AS search
RUN apt-get update \
    && apt-get install --yes --no-install-recommends build-essential musl-tools \
    && rm -rf /var/lib/apt/lists/*
RUN mise install rust
COPY LICENSE ./
COPY mailarkiv-search/ mailarkiv-search/
RUN mise run search:build

# Dependencies first, so a source change reuses their layers. Node needs
# libatomic on arm64.
FROM base AS server
RUN apt-get update \
    && apt-get install --yes --no-install-recommends libatomic1 \
    && rm -rf /var/lib/apt/lists/*
RUN mise install go bun node
COPY go.mod go.sum ./
RUN mise exec -- go mod download
COPY frontend/package.json frontend/bun.lock frontend/
RUN cd frontend && mise exec -- bun install --frozen-lockfile --ignore-scripts
COPY cmd/ cmd/
COPY internal/ internal/
COPY frontend/ frontend/
# Without VERSION the server reports what Go stamps, (devel) without .git.
ARG VERSION=""
RUN MAILARKIV_VERSION="$VERSION" mise run server:build

# Distroless has no shell, so the data volume directory is made here.
FROM base AS dirs
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
# The server starts the search program from its own directory.
COPY --from=server /src/bin/mailarkiv /usr/local/bin/mailarkiv
COPY --from=search /src/bin/mailarkiv-search /usr/local/bin/mailarkiv-search
# A new named volume copies this owner and mode, so only the service user can
# read it. COPY would otherwise make the directory 0755.
COPY --from=dirs --chown=65532:65532 --chmod=0700 /out/data /data
# The license covers the versions that include it, so the image carries it.
COPY LICENSE /usr/share/doc/mailarkiv/LICENSE
LABEL org.opencontainers.image.title="MailArkiv" \
      org.opencontainers.image.description="A self-hosted email archive with IMAP collection, EML import, full-text search, and export through a web interface." \
      org.opencontainers.image.source="https://github.com/maltehedderich/mailarkiv" \
      org.opencontainers.image.licenses="FSL-1.1-ALv2"
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/mailarkiv"]
# serve's default address, 127.0.0.1, can't be reached through a published
# port. Mount a read-only secret key file and set MAILARKIV_KEY_FILE (or pass
# --key-file) to collect over IMAP.
CMD ["serve", "--data-dir", "/data", "--listen", ":8080"]
