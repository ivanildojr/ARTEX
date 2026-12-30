#!/usr/bin/env bash
# ARTEX install script: ① all Docker  ② local build and run
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){  local p="$1" d="${2:-}" a; read -rp "$p${d:+ [$d]}: " a; echo "${a:-$d}"; }
rand(){ head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24; }

# ── docker environment check / automatic install ───────────────────
ensure_docker(){
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    ok "docker and docker compose detected"; return
  fi
  warn "Not found: docker / docker compose"
  case "$(uname -s)" in
    Linux)
      # Do not pipe a remote script (get.docker.com) into a root shell. Install
      # Docker from your distribution's signed packages or Docker's signed apt/dnf
      # repository, then run this script again.
      die "Install Docker Engine + the compose plugin from signed packages (see https://docs.docker.com/engine/install/), then re-run ./install.sh" ;;
    Darwin) die "On macOS please install Docker Desktop: https://www.docker.com/products/docker-desktop/" ;;
    *)      die "Install docker yourself and retry" ;;
  esac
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

# ── ① all Docker ───────────────────────────────
install_docker(){
  ensure_docker
  if [ ! -f .env ]; then
    cp .env.example .env 2>/dev/null || true
    local pw key
    pw="$(ask 'Postgres password (Enter to generate randomly)' "$(rand)")"
    key="$(ask 'ANTHROPIC_API_KEY (may be empty, configure later in the UI)' '')"
    sed -i.bak "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=${pw}|" .env
    sed -i.bak "s|^ANTHROPIC_API_KEY=.*|ANTHROPIC_API_KEY=${key}|" .env
    rm -f .env.bak
    ok ".env generated (POSTGRES_PASSWORD set)"
  else
    info "Using the existing .env"
  fi
  # Do not pull the artex image from a registry (the upstream image was removed,
  # and a later image under that name would not match the reviewed source):
  # build it locally from this source tree.
  build_image
  info "Starting services..."
  docker compose up -d
  ok "Started → http://localhost:8787"
  info "View logs: docker compose logs -f artex"
}

# ── ② local build and run ──────────────────────────────
install_local(){
  echo "Database setup options:"
  echo "  1) connect to an existing PostgreSQL"
  echo "  2) start a PostgreSQL with Docker (requires docker)"
  case "$(ask 'Choose' 1)" in
    2)
      ensure_docker
      local pw; pw="$(ask 'Postgres password (Enter for random)' "$(rand)")"
      docker run -d --name artex-pg -p 5432:5432 \
        -e POSTGRES_USER=artex -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB=artex \
        -v artex-pg:/var/lib/postgresql/data postgres:16-alpine
      DB_HOST=127.0.0.1 DB_PORT=5432 DB_USER=artex DB_PASS="$pw" DB_NAME=artex DB_SSL=disable ;;
    *)
      DB_HOST="$(ask 'Database host' 127.0.0.1)"
      DB_PORT="$(ask 'Port' 5432)"
      DB_USER="$(ask 'User' artex)"
      DB_PASS="$(ask 'Password' '')"
      DB_NAME="$(ask 'Database name' artex)"
      DB_SSL="$(ask 'sslmode (disable/require)' disable)" ;;
  esac

  # Generate config.json
  cat > config.json <<JSON
{
  "database": {
    "host": "${DB_HOST}",
    "port": ${DB_PORT},
    "user": "${DB_USER}",
    "password": "${DB_PASS}",
    "dbname": "${DB_NAME}",
    "sslmode": "${DB_SSL}"
  }
}
JSON
  ok "Generated config.json"

  # go environment check
  command -v go >/dev/null 2>&1 || die "Go not found, please install Go (>=1.26) first: https://go.dev/dl/"
  ok "Go: $(go version)"

  # the embedded frontend needs node to produce the static output
  if command -v npm >/dev/null 2>&1; then
    info "Building frontend static assets…"
    ( cd web && npm ci && npm run build:static )
    rm -rf server/webui/dist && cp -r web/out server/webui/dist
    info "Compiling the single embedded binary…"
    CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
  else
    warn "npm not found: building a backend **without the embedded frontend** (run the frontend separately with npm run dev)"
    CGO_ENABLED=0 go build -o artex ./cmd/artex
  fi
  ok "Build complete → ./artex"

  info "Starting… (Ctrl-C to exit)"
  ./artex
}

echo "=============================="
echo "  ARTEX installation"
echo "  1) Install everything with Docker"
echo "  2) Run locally (go build)"
echo "=============================="
case "$(ask 'Choose' 1)" in
  1) install_docker ;;
  2) install_local ;;
  *) die "Invalid choice" ;;
esac
