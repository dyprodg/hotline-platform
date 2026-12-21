#!/usr/bin/env bash
# Runs the pinned kubeseal. Built from Go source after checking the module
# hash in deploy/orion/addons/versions.env. Arguments go straight to kubeseal.
#
# Needs go and jq.
set -euo pipefail

# shellcheck source=deploy/orion/addons/versions.env
source "$(dirname "$0")/../deploy/orion/addons/versions.env"

module="${SEALED_SECRETS_MODULE}@${SEALED_SECRETS_VERSION}"
sum=$(go mod download -json "$module" | jq -r .Sum)
[[ "$sum" == "$SEALED_SECRETS_SUM" ]] || { echo "kubeseal: $module has the hash $sum, expected $SEALED_SECRETS_SUM" >&2; exit 1; }
exec go run "${SEALED_SECRETS_MODULE}/cmd/kubeseal@${SEALED_SECRETS_VERSION}" "$@"
