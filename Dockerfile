# syntax=docker/dockerfile:1
# Build stage: static binary, no cgo, reproducible flags.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/hotline-sim ./cmd/hotline-sim

# Runtime stage: distroless, no shell, non-root, pinned by digest.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/hotline-sim /usr/local/bin/hotline-sim
COPY scenarios /scenarios
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/hotline-sim"]
CMD ["run", "-scenario", "/scenarios/normal-week.yaml"]
