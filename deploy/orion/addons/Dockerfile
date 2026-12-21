# Builds one Go program from a module version, after checking the module's
# hash. The hashes of all its dependencies come from the module's own go.sum.
# Used by deploy/orion/addons.sh; the pinned values are in versions.env.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG MODULE
ARG VERSION
ARG SUM
ARG PACKAGE
# Two compile jobs at most: this also runs on a server with other tenants.
RUN set -eu; \
    go mod download -json "$MODULE@$VERSION" > /tmp/module.json; \
    grep -qF "\"Sum\": \"$SUM\"" /tmp/module.json || { echo "unexpected module hash:"; cat /tmp/module.json; exit 1; }; \
    cd "$(sed -n 's/.*"Dir": "\(.*\)".*/\1/p' /tmp/module.json)"; \
    CGO_ENABLED=0 GOMAXPROCS=2 go build -p 2 -trimpath -ldflags="-s -w" -o /out/app "$PACKAGE"

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]
