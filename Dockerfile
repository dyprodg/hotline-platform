# syntax=docker/dockerfile:1
# One Dockerfile for every binary in cmd/. SERVICE selects which one.
#
#   docker build --build-arg SERVICE=kpi-service -t kpi-service .
#
# docker-bake.hcl builds all of them in one go. The wallboard-api image is the
# stage of that name: the same binary plus the built front end in /web.

# Build stage: static binary, no cgo, reproducible flags.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG SERVICE=hotline-sim
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X github.com/dyprodg/hotline-platform/internal/platform.Version=${VERSION}" \
    -o /out/app ./cmd/${SERVICE}

# The front end needs hotline-sim for its sample report.
FROM build AS sim
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hotline-sim ./cmd/hotline-sim

# Front end: static files only, nothing of Node reaches a runtime image.
FROM node:26.15-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
COPY scenarios /src/scenarios
COPY --from=sim /out/hotline-sim /usr/local/bin/hotline-sim
RUN HOTLINE_SIM=/usr/local/bin/hotline-sim npm run build

# Runtime stage: distroless, no shell, non-root, pinned by digest.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS service
ARG SERVICE=hotline-sim
LABEL org.opencontainers.image.source="https://github.com/dyprodg/hotline-platform" \
      org.opencontainers.image.title="${SERVICE}" \
      org.opencontainers.image.licenses="NOASSERTION"
COPY --from=build /out/app /app
COPY scenarios /scenarios
USER nonroot:nonroot
ENTRYPOINT ["/app"]

# wallboard-api serves the front end from /web (WEB_DIR); read-only, owned by root.
FROM service AS wallboard-api
COPY --from=web /src/web/dist /web

# crm-service writes its journal to /data (CRM_DATA_DIR). The empty directory
# belongs to nonroot, so a fresh Docker volume mounted there is writable; in
# Kubernetes, fsGroup does the same for the volume.
FROM build AS crm-data
RUN mkdir -p /out/data
FROM service AS crm-service
COPY --from=crm-data --chown=65532:65532 /out/data /data

# Default: every other service.
FROM service
