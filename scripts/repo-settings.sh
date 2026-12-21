#!/usr/bin/env bash
# Applies the repository's security and merge settings with the GitHub CLI.
# Idempotent: safe to run again after a change. Needs `gh auth login` with
# admin rights on the repository.
#
#   scripts/repo-settings.sh [owner/repo]
set -euo pipefail

REPO="${1:-dyprodg/hotline-platform}"
API="repos/${REPO}"

echo "Merge settings: squash only, PR title as commit, delete merged branches"
gh api "$API" -X PATCH --silent \
  -F allow_squash_merge=true \
  -F allow_merge_commit=false \
  -F allow_rebase_merge=false \
  -f squash_merge_commit_title=PR_TITLE \
  -f squash_merge_commit_message=PR_BODY \
  -F delete_branch_on_merge=true \
  -F allow_auto_merge=true

echo "Secret scanning and push protection"
gh api "$API" -X PATCH --silent --input - <<'JSON'
{"security_and_analysis": {
  "secret_scanning": {"status": "enabled"},
  "secret_scanning_push_protection": {"status": "enabled"}
}}
JSON

echo "Dependabot alerts and security updates"
gh api "$API/vulnerability-alerts" -X PUT --silent
gh api "$API/automated-security-fixes" -X PUT --silent

echo "Private vulnerability reporting"
gh api "$API/private-vulnerability-reporting" -X PUT --silent

echo "Actions: read-only token by default, workflows may not approve PRs"
gh api "$API/actions/permissions/workflow" -X PUT --silent \
  -f default_workflow_permissions=read \
  -F can_approve_pull_request_reviews=false

echo "Ruleset for main: PR required, green checks, no force push or deletion"
RULESET=$(cat <<'JSON'
{
  "name": "protect-main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
  "rules": [
    {"type": "deletion"},
    {"type": "non_fast_forward"},
    {"type": "required_linear_history"},
    {"type": "pull_request", "parameters": {
      "required_approving_review_count": 0,
      "dismiss_stale_reviews_on_push": true,
      "require_code_owner_review": false,
      "require_last_push_approval": false,
      "required_review_thread_resolution": true
    }},
    {"type": "required_status_checks", "parameters": {
      "strict_required_status_checks_policy": true,
      "required_status_checks": [
        {"context": "Lint"},
        {"context": "Test"},
        {"context": "Scenarios"},
        {"context": "Security"},
        {"context": "Web"},
        {"context": "Container"},
        {"context": "Kubernetes"},
        {"context": "AWS"},
        {"context": "Analyze Go"}
      ]
    }}
  ]
}
JSON
)
EXISTING=$(gh api "$API/rulesets" --jq '.[] | select(.name=="protect-main") | .id')
if [[ -n "$EXISTING" ]]; then
  gh api "$API/rulesets/$EXISTING" -X PUT --silent --input - <<<"$RULESET"
else
  gh api "$API/rulesets" -X POST --silent --input - <<<"$RULESET"
fi

echo "Done. Settings for ${REPO} applied."
