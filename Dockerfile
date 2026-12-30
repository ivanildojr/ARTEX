# syntax=docker/dockerfile:1
#
# Runtime image (nothing is compiled inside): installs common tools and adds the **prebuilt single Linux binary**.
# The binary is cross-compiled by the CI binaries job (pure Go, no QEMU) and placed per target architecture at
# dist/<TARGETARCH>/artex in the build context. This way multi-arch builds only emulate the apt layer for arm64,
# not the Next/Go build, which is much faster.
#
# To build the image locally by hand, prepare the binary first:
#   cd web && npm run build:static && cd ..
#   cp -r web/out server/webui/dist
#   CGO_ENABLED=0 GOARCH=amd64 go build -tags embedui -o dist/amd64/artex ./cmd/artex
#   docker build -t artex:local .
# Base image pinned by digest (multi-arch index of python:3.12-slim-bookworm as
# of 2026-11-24), so a re-pushed tag cannot silently change what gets built.
# To update: look up the new index digest, review, and replace it here.
FROM python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64
ARG TARGETARCH
# NodeSource repository signing key, pinned by fingerprint. The key is checked
# before it is trusted, instead of piping NodeSource's setup script into bash.
ARG NODESOURCE_KEY_FPR=6F71F525282841EEDAF851B42F59B5F99B1BE0B4
# Common tools: ripgrep / curl / vim, plus a set of recon staples (add or remove as needed).
# Node is installed from NodeSource (20.x): bookworm's apt nodejs is 18, and Playwright requires >=20.
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates ripgrep curl wget vim git jq unzip gnupg \
      dnsutils iputils-ping netcat-openbsd inetutils-telnet whois nmap \
    && curl -fsSL https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key -o /tmp/nodesource.key \
    && gpg --show-keys --with-colons /tmp/nodesource.key | grep -q "^fpr:::::::::${NODESOURCE_KEY_FPR}:" \
    && gpg --dearmor -o /usr/share/keyrings/nodesource.gpg /tmp/nodesource.key \
    && rm -f /tmp/nodesource.key \
    && echo "deb [signed-by=/usr/share/keyrings/nodesource.gpg] https://deb.nodesource.com/node_20.x nodistro main" \
         > /etc/apt/sources.list.d/nodesource.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends nodejs \
    && rm -rf /var/lib/apt/lists/*
# Preinstall Playwright MCP and CLI (global), so npx downloads nothing at runtime.
# @playwright/mcp: the browser MCP runs `npx @playwright/mcp` directly (already installed globally, no -y/@latest needed).
# @playwright/cli: provides playwright-cli; after installing, verify it runs with --help.
# Also install playwright (browser management), then use --with-deps to preload chromium and its system dependencies,
# so MCP/CLI work on first start inside the container without downloading a browser.
# Exact versions instead of @latest. playwright is pinned to the same version
# that @playwright/mcp and @playwright/cli depend on, so the chromium installed
# below matches the one they drive. Bump all three together after review.
RUN npm install -g @playwright/mcp@0.0.86 @playwright/cli@0.1.25 playwright@1.66.0-alpha-2026-11-18 \
    && playwright-cli --help \
    && playwright install --with-deps chromium \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
# Prebuilt binary for the matching architecture (dist/amd64/artex or dist/arm64/artex)
COPY dist/${TARGETARCH}/artex /app/artex
# Supervisor start script: after the process exits, the exit code decides whether to relaunch; the one-click update in the UI relies on it to swap versions.
# It also forwards SIGTERM to artex: docker stop only signals PID 1,
# and without forwarding artex never receives it, cannot shut down gracefully and is SIGKILLed after 10 seconds.
COPY start.sh /app/start.sh
RUN chmod +x /app/artex /app/start.sh
COPY skills/ /app/skills/
# data/ (SQLite + jwt.key) persistence point
VOLUME ["/app/data"]
EXPOSE 8787 8788
ENTRYPOINT ["/app/start.sh"]
CMD ["-addr", ":8787", "-proxy", ":8788"]
