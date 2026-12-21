#!/usr/bin/env bash
# Encrypts the NATS seeds for the cluster and writes what the Helm chart needs
# (nats.auth.sealedDir):
#
#   nats-<service>.sealed.yaml  SealedSecret, only the cluster can decrypt it
#   nats-public-keys.yaml       public keys the NATS server accepts
#
#   scripts/seal-secrets.sh --cert CERT --out DIR                   # rotate
#   scripts/seal-secrets.sh --cert CERT --out DIR --drop-previous   # finish
#   scripts/seal-secrets.sh --cert CERT --out DIR --reseal          # new certificate
#
# The seeds come from the environment: NATS_SEED_SIMULATOR,
# NATS_SEED_EVENT_GATEWAY and NATS_SEED_KPI_SERVICE. They are never written to
# disk or passed as an argument. A changed seed becomes the current key and the
# key before it stays valid as the previous one until --drop-previous. Without
# a change nothing is written.
#
# Needs bash, base64 and go (jq for the pinned kubeseal).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SERVICES=(simulator event-gateway kpi-service)
NAMESPACE=hotline
PREFIX=hotline-nats-
CERT="" OUT="" DROP=0 RESEAL=0

die() { echo "seal-secrets: $*" >&2; exit 1; }
usage() { die "usage: seal-secrets.sh --cert FILE --out DIR [--drop-previous] [--reseal]"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --cert) [[ $# -ge 2 ]] || usage; CERT=$2; shift 2 ;;
    --out) [[ $# -ge 2 ]] || usage; OUT=$2; shift 2 ;;
    --drop-previous) DROP=1; shift ;;
    --reseal) RESEAL=1; shift ;;
    *) usage ;;
  esac
done
[[ -n "$CERT" && -n "$OUT" ]] || usage
[[ -s "$CERT" ]] || die "there is no sealing certificate at $CERT. It is created on the server: run deploy/orion/addons.sh there and commit the certificate (deploy/orion/README.md, 'Secrets')"

natskey() { (cd "$ROOT" && go run ./scripts/natskey "$@"); }
seed_of() { # service
  local var
  var="NATS_SEED_$(tr 'a-z-' 'A-Z_' <<<"$1")"
  printf '%s' "${!var:-}"
}

# Check everything before writing anything: a rotation is never left halfway.
missing=""
for s in "${SERVICES[@]}"; do
  [[ -n "$(seed_of "$s")" ]] || missing+=" NATS_SEED_$(tr 'a-z-' 'A-Z_' <<<"$s")"
done
[[ -z "$missing" ]] || die "not set:$missing. Create one with: go run ./scripts/natskey generate | gh secret set NAME --env production"

KEYS_FILE="$OUT/nats-public-keys.yaml"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
{
  echo "# Written by scripts/seal-secrets.sh. Public NATS user keys, not secrets."
  echo "# The current key comes first; a second one is the previous key, valid until"
  echo "# the rotation is finished."
} >"$TMP/keys"

all=" "
for s in "${SERVICES[@]}"; do
  public=$(seed_of "$s" | natskey public) || die "the seed of $s is not valid"
  [[ "$all" != *" $public "* ]] || die "$s has the same seed as another service"
  all+="$public "

  current=""
  previous=""
  if [[ -f "$KEYS_FILE" ]]; then
    read -r current previous <<<"$(sed -n "s/^$s: \[\(.*\)\]\$/\1/p" "$KEYS_FILE" | tr -d ',')" || true
  fi
  if [[ "$public" != "$current" ]]; then
    previous=$current
    current=$public
  fi
  [[ $DROP == 0 ]] || previous=""
  echo "$s: [$current${previous:+, $previous}]" >>"$TMP/keys"

  # Sealing gives a different result every time, so only seal what changed.
  file="nats-$s.sealed.yaml"
  if [[ $RESEAL == 1 || ! -f "$OUT/$file" ]] || ! grep -q "hotline/nats-user: $public\$" "$OUT/$file"; then
    data=$(seed_of "$s" | base64 | tr -d '\n')
    # printf is a shell builtin: the seed never shows up in a process list.
    # The annotation is not called "...key": gitleaks would take the public
    # key for a secret.
    printf '{"apiVersion":"v1","kind":"Secret","metadata":{"name":"%s","namespace":"%s","annotations":{"hotline/nats-user":"%s"}},"data":{"seed":"%s"}}' \
      "$PREFIX$s" "$NAMESPACE" "$public" "$data" |
      "$ROOT/scripts/kubeseal.sh" --cert "$CERT" --format yaml >"$TMP/$file" || die "sealing $s failed"
  fi
  echo "$s: current $current${previous:+, previous $previous still accepted}"
done

mkdir -p "$OUT"
for f in "$TMP"/*.sealed.yaml; do
  [[ -f "$f" ]] && cp "$f" "$OUT/"
done
cp "$TMP/keys" "$KEYS_FILE"
