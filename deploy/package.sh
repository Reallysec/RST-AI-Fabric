#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.
# Builds an offline installation package of the community edition, with Docker and Go:
#   deploy/package.sh <version> <amd64|arm64>
# Output: dist/rst-ai-fabric-<version>-linux-<arch>.tar.gz with images, compose file and installer.
# Nothing is signed: update GPU node agents by hand, and upgrade as in docs/deploy-guide.md section 9.
set -euo pipefail

VERSION=${1:?version required}
ARCH=${2:?arch required (amd64|arm64)}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
NAME=rst-ai-fabric-$VERSION-linux-$ARCH
OUT=$ROOT/dist/$NAME
PG_IMAGE=postgres:17-alpine
cd "$ROOT"

build() { CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath -ldflags "-s -w -X main.Version=$VERSION" -o "$1" "$2"; }

rm -rf "$OUT" "$OUT.tar" "$OUT.tar.gz"
mkdir -p "$OUT/agent" "$OUT/upgrade-helper" "$OUT/monitoring"
docker buildx build --platform "linux/$ARCH" --build-arg VERSION="$VERSION" -t "rst-ai-fabric:$VERSION" --load .
docker pull --platform "linux/$ARCH" "$PG_IMAGE"
docker save --platform "linux/$ARCH" "rst-ai-fabric:$VERSION" "$PG_IMAGE" | gzip > "$OUT/images.tar.gz"

cp deploy/docker-compose.yml deploy/install.sh "$OUT/"
sed "s/^RST_FABRIC_VERSION=.*/RST_FABRIC_VERSION=$VERSION/" deploy/.env.example > "$OUT/.env.example"
build "$OUT/agent/rst-ai-fabric-agent" ./cmd/agent
cp deploy/rst-ai-fabric-agent.service "$OUT/agent/"
build "$OUT/upgrade-helper/rst-ai-fabric-updater" ./cmd/updater
cp deploy/rst-ai-fabric-updater.service "$OUT/upgrade-helper/"
cp docs/deploy-guide.md LICENSE NOTICE THIRD-PARTY-NOTICES.md "$OUT/"
cp -r deploy/prometheus deploy/grafana "$OUT/monitoring/"
cp -r deploy/helm "$OUT/"
mkdir -p "$OUT/release-notes" && cp docs/releases/*.md "$OUT/release-notes/"
for c in "$OUT"/helm/*/Chart.yaml; do sed "s/^appVersion:.*/appVersion: \"$VERSION\"/" "$c" > "$c.new" && mv "$c.new" "$c"; done

# Modes are set here, because a checkout on Windows has none.
EXEC=("$NAME/install.sh" "$NAME/agent/rst-ai-fabric-agent" "$NAME/upgrade-helper/rst-ai-fabric-updater")
TAR=(tar -C "$ROOT/dist" --owner=0 --group=0 --numeric-owner)
"${TAR[@]}" --mode='u=rwX,go=rX' "${EXEC[@]/#/--exclude=}" -cf "$OUT.tar" "$NAME"
"${TAR[@]}" --mode=755 -rf "$OUT.tar" "${EXEC[@]}"
gzip -f "$OUT.tar"
echo "built $OUT.tar.gz"
