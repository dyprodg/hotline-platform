# syntax=docker/dockerfile:1
# One Dockerfile for every binary in cmd/. SERVICE selects which one.
#
#   docker build --build-arg SERVICE=kpi-service -t kpi-service .
#
# docker-bake.hcl builds all of them in one go.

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

# Runtime stage: distroless, no shell, non-root, pinned by digest.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG SERVICE=hotline-sim
LABEL org.opencontainers.image.source="https://github.com/dyprodg/hotline-platform" \
      org.opencontainers.image.title="${SERVICE}" \
      org.opencontainers.image.licenses="NOASSERTION"
COPY --from=build /out/app /app
COPY scenarios /scenarios
USER nonroot:nonroot
ENTRYPOINT ["/app"]
