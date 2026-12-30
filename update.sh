#!/usr/bin/env bash
# ARTEX update script: (1) Docker update (rebuild the image locally)  (2) local build update (rebuild the binary)
# The counterpart of install.sh: install does the first deployment, update upgrades to a new version.
# DB migrations need no manual step: artex idempotently reruns schema.sql at every startup (including ADD COLUMN/CREATE
# INDEX IF NOT EXISTS), so "restart is migration". Data (pgdata volume, ./data, ./skills) is not affected.
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){  local p="$1" d="${2:-}" a; read -rp "$p${d:+ [$d]}: " a; echo "${a:-$d}"; }

# ── Optional: sync the repository to the latest code (compose/scripts/local build sources all update through it)───────
sync_repo(){
  [ -d .git ] && command -v git >/dev/null 2>&1 || { warn "not a git working copy, skipping git pull"; return; }
  [ "$(ask 'Pull the latest code (git pull --ff-only)? (y/n)' y)" = y ] || return
  if ! git pull --ff-only; then
    warn "git pull could not fast-forward (local changes or diverged branch): handle manually and retry; continuing with the current code"
  fi
}

# ── Build the artex image locally ───────────────
# The Dockerfile copies a prebuilt binary from dist/<arch>/artex, so build it
# for the Docker daemon's architecture first, then build the image.
build_image(){
  local arch
  arch="$(docker version --format '{{.Server.Arch}}')" || die "Cannot query the Docker daemon architecture"
  info "Building artex binary for linux/${arch}..."
  ARTEX_OUTPUT="dist/${arch}/artex" ./build.sh --target "linux/${arch}"
  info "Building local artex image (artex:local)..."
  docker compose build artex
}

# ── ① Docker update ───────────────────────────────
update_docker(){
  command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1 \
    || die "docker / docker compose not detected, install and deploy with ./install.sh first"
  [ -f .env ] || die ".env not found, run ./install.sh first to complete the initial deployment"

  # The artex image is no longer pulled from a registry (the upstream image was
  # removed and a later one would not match the reviewed source). The new version comes from the
  # reviewed source tree (git pull above): rebuild the binary, then the image.
  build_image

  # Only touch artex: postgres is pinned to 16-alpine and does not need to follow upgrades (pulling it just wastes bandwidth,
  # and major version changes carry compatibility risk). artex declares depends_on postgres, so with a service name
  # up starts pg automatically if it is not running; if running it is left as is, not recreated.
  info "Restarting artex (schema migrates automatically on start)..."
  docker compose up -d artex
  ok "update complete → http://localhost:8787"
  info "View logs: docker compose logs -f artex"
  info "clean up old images (optional): docker image prune -f"
}

# ── ② local build update ──────────────────────────────
update_local(){
  command -v go >/dev/null 2>&1 || die "Go (>=1.26) not detected: https://go.dev/dl/"
  [ -f config.json ] || warn "config.json not found; for a first deployment use ./install.sh"
  ok "Go: $(go version)"

  if command -v npm >/dev/null 2>&1; then
    info "rebuilding frontend static assets…"
    ( cd web && npm ci && npm run build:static )
    rm -rf server/webui/dist && cp -r web/out server/webui/dist
    info "recompiling the embedded single binary…"
    CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
  else
    warn "npm not detected: building the backend **without the embedded frontend** (run npm run dev separately for the frontend)"
    CGO_ENABLED=0 go build -o artex ./cmd/artex
  fi
  ok "Build complete → ./artex"
  warn "restart the running artex process to apply (the schema is migrated automatically on restart)"
}

echo "=============================="
echo "  ARTEX update"
echo "  1) Docker update (rebuild image locally)"
echo "  2) local update (go rebuild)"
echo "=============================="
case "$(ask 'Choose' 1)" in
  1) sync_repo; update_docker ;;
  2) sync_repo; update_local ;;
  *) die "Invalid choice" ;;
esac
