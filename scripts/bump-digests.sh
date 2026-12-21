#!/usr/bin/env bash
# Pins released images: writes their digests into image.digest of the
# demo-server values. Only the digest values change; comments, order and every
# other line stay as they are. Running it twice changes nothing.
#
#   scripts/bump-digests.sh --metadata bake.json      # docker buildx bake metadata
#   scripts/bump-digests.sh --metadata - < bake.json
#   scripts/bump-digests.sh simulator=sha256:... kpi-service=sha256:...
#
# The services already listed under image.digest are the ones that get
# deployed. With --metadata every one of them must be present, so a release is
# never pinned halfway; images the chart does not deploy are ignored. Pairs may
# name a subset, but only listed services.
#
# Needs bash, awk and, for --metadata, jq.
set -euo pipefail

VALUES=deploy/helm/hotline-platform/values-orion.yaml
METADATA=""
PAIRS=""

die() { echo "bump-digests: $*" >&2; exit 1; }
usage() { die "usage: bump-digests.sh [--values FILE] (--metadata FILE|- | IMAGE=DIGEST...)"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --values) [[ $# -ge 2 ]] || usage; VALUES=$2; shift 2 ;;
    --metadata) [[ $# -ge 2 ]] || usage; METADATA=$2; shift 2 ;;
    -*) usage ;;
    *=*) PAIRS+="${1%%=*} ${1#*=}"$'\n'; shift ;;
    *) usage ;;
  esac
done
[[ -f "$VALUES" ]] || die "$VALUES not found"
if [[ -n "$METADATA" ]]; then
  [[ -z "$PAIRS" ]] || usage
  # Keyed by target; image.name may list several tags of the same image.
  PAIRS=$(jq -r '.[] | objects | select(."containerimage.digest")
    | "\(."image.name" | split(",")[0]) \(."containerimage.digest")"' "$METADATA") ||
    die "cannot read the bake metadata"
fi
[[ -n "$PAIRS" ]] || die "no image digests given"

# Normalise to "service digest" lines: registry path and tag are dropped.
DIGESTS=""
while read -r name digest; do
  [[ -n "$name" ]] || continue
  name=${name##*/}
  name=${name%%:*}
  [[ "$name" =~ ^[a-z0-9-]+$ ]] || die "invalid image name '$name'"
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || die "invalid digest '$digest' for $name"
  case $'\n'"$DIGESTS" in *$'\n'"$name "*) die "$name is given twice" ;; esac
  DIGESTS+="$name $digest"$'\n'
done <<<"$PAIRS"

OUT=$(mktemp)
trap 'rm -f "$OUT"' EXIT
DIGESTS="$DIGESTS" STRICT="${METADATA:+1}" awk '
  function fail(msg) { print "bump-digests: " msg > "/dev/stderr"; failed = 1; exit 1 }
  BEGIN {
    n = split(ENVIRON["DIGESTS"], lines, "\n")
    for (i = 1; i <= n; i++) if (split(lines[i], f, " ") == 2) want[f[1]] = f[2]
  }
  # Track the position in the document; comments and blank lines do not end a block.
  /^[^ #]/          { image = ($0 ~ /^image:/); digest = 0 }
  /^  [^ #]/        { digest = (image && $0 ~ /^  digest:[ ]*(#.*)?$/) }
  digest && /^    [a-z0-9-]+:/ {
    match($0, /^    [a-z0-9-]+:/)
    name = substr($0, 5, RLENGTH - 5)
    rest = substr($0, RLENGTH + 1)
    comment = match(rest, /[ ]+#.*$/) ? substr(rest, RSTART) : ""
    seen[name] = 1
    count++
    if (name in want) $0 = "    " name ": " want[name] comment
    else if (ENVIRON["STRICT"]) fail("no digest for " name)
  }
  { print }
  END {
    if (failed) exit 1
    if (!count) fail("no services listed under image.digest")
    if (!ENVIRON["STRICT"]) for (name in want) if (!(name in seen)) fail(name " is not listed under image.digest")
  }
' "$VALUES" >"$OUT"

if cmp -s "$OUT" "$VALUES"; then
  echo "$VALUES is up to date"
else
  cat "$OUT" >"$VALUES" # keeps the file mode
  echo "$VALUES updated"
fi
