# syntax=docker/dockerfile:1
# Builds the console and embeds it into a single static server binary.
#
# Cross-builds: the console and the Go binaries are built on the build
# machine's own platform (the console is architecture-independent, Go
# cross-compiles), and the final stage runs no commands, so linux/arm64
# images build on an amd64 machine without CPU emulation.

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
# Type-checked by the build: a test of the console reads it.
COPY internal/modelcatalog/catalog.json /src/internal/modelcatalog/
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG VERSION=dev
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags embedweb -trimpath \
    -ldflags "-s -w -X main.Version=${VERSION}" -o /out/rst-ai-fabric ./cmd/server
# Host upgrade helper of this release (same architecture as the image).
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
    -o /out/rst-ai-fabric-updater ./cmd/updater
# The agent for a Kubernetes cluster runs from this image too (deploy/helm/rst-ai-fabric-cluster).
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
    -o /out/rst-ai-fabric-agent ./cmd/agent
# Empty directory for the API key encryption key; copied below with its owner
# so the "secrets" named volume starts out writable by uid 10001.
RUN mkdir -m 700 /out/secrets

FROM alpine:3.22
# No RUN in this stage (see above). CA certificates come with the base image
# (ca-certificates-bundle); time zones are compiled into the server (time/tzdata).
COPY --from=server /out/rst-ai-fabric /out/rst-ai-fabric-agent /usr/local/bin/
# Signed agent binaries for GPU node auto-update (filled by deploy/package.sh;
# only a README in plain builds, which leaves auto-update unavailable).
COPY deploy/agent-bundle/ /usr/local/share/rst-ai-fabric/agent/
# Deploy files of this release, read by the host updater during a one-click
# upgrade (the image itself is what the release signature covers).
COPY deploy/docker-compose.yml /usr/local/share/rst-ai-fabric/deploy/
COPY LICENSE LICENSE-COMMERCIAL.md NOTICE THIRD-PARTY-NOTICES.md /usr/share/doc/rst-ai-fabric/
COPY --from=server /out/rst-ai-fabric-updater /usr/local/share/rst-ai-fabric/deploy/rst-ai-fabric-updater
COPY --from=server --chown=10001:10001 /out/secrets /var/lib/rst-ai-fabric/secrets
# Unprivileged uid/gid 10001 (owner of the updater spool on the host).
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/rst-ai-fabric"]
