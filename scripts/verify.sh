#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.
# The checks to run before a change is merged.
#
#   scripts/verify.sh        go vet, go test, the community edition builds without ee/,
#                            web type check, lint and unit tests
#   scripts/verify.sh full   the above plus the web build, scripts/smoke.mjs when SMOKE_URL is set,
#                            and the Playwright smoke suite (web/e2e) when E2E_PASSWORD is set
#
# While working, run only the related tests, e.g. `go test ./internal/gateway/`.
set -euo pipefail
cd "$(dirname "$0")/.."

level="${1:-}"
# Tests that need PostgreSQL run when this is set; the packages share that one database.
if [ -n "${RST_FABRIC_TEST_DATABASE_URL:-}" ]; then export GOFLAGS="${GOFLAGS:-} -p=1"; fi
step() { printf '\n== %s\n' "$*"; }

step "license headers"; node scripts/spdx.mjs --check
step "go vet";          go vet ./...
step "go test";         go test ./...

# The community edition is this repository without ee/ and cmd/server/ee.go.
if [ -d ee ]; then
  step "community edition"
  overlay="$(mktemp)"
  trap 'rm -f "$overlay"' EXIT
  echo '{"Replace":{"cmd/server/ee.go":""}}' > "$overlay"
  if command -v cygpath >/dev/null; then overlay_arg="$(cygpath -m "$overlay")"; else overlay_arg="$overlay"; fi
  deps="$(go list -deps -test -overlay "$overlay_arg" ./cmd/... ./internal/... ./web)"
  if grep '/rst-ai-fabric/ee' <<<"$deps"; then
    echo "only cmd/server/ee.go may import ee/" >&2
    exit 1
  fi
  if grep -rnE "(from|import)[[:space:](]*['\"](@|\.{1,2})/(.*/)?ee/" web/src --include='*.ts' --include='*.tsx' --exclude-dir=ee; then
    echo "only web/src/ee-registry.ts may load web/src/ee" >&2
    exit 1
  fi
  go vet -overlay "$overlay_arg" ./cmd/server
  go test -overlay "$overlay_arg" ./cmd/server
fi

step "web type check";  (cd web && npx tsc -b)
step "web lint";        (cd web && npm run lint --silent)
step "web unit tests";  (cd web && npx vitest run)
step "third-party notices"; node scripts/notices.mjs --check

if [ "$level" = "full" ]; then
  step "web build";     (cd web && npx vite build)
  if [ -n "${SMOKE_URL:-}" ]; then
    step "smoke $SMOKE_URL"; node scripts/smoke.mjs
  else
    echo "skipped smoke: set SMOKE_URL and SMOKE_PASSWORD to run it against a running instance"
  fi
  if [ -n "${E2E_PASSWORD:-}" ]; then
    step "web e2e ${E2E_BASE_URL:-http://127.0.0.1:5173}"; (cd web && npx playwright test)
  else
    echo "skipped e2e: set E2E_PASSWORD (and E2E_BASE_URL) to run web/e2e against a running console"
  fi
fi

printf '\nverify %s: ok\n' "${level:-basic}"
