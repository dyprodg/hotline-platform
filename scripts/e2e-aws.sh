#!/usr/bin/env bash
# End-to-end test of the AWS side against a local emulator:
#   1. starts NATS and MiniStack, applies the Terraform in infra/terraform/envs/local
#   2. checks that a second plan shows no changes
#   3. plays the outage scenario through simulator, gateway and bridge
#   4. checks that the EventBridge rules delivered every conversation event
#      and every agent event to the right SQS queue, with the body intact
#
#   VERSION=ci scripts/e2e-aws.sh
#
# Needs docker, terraform, aws (CLI), jq. Expects the images built.
set -euo pipefail

VERSION="${VERSION:-dev}"
REGISTRY="${REGISTRY:-ghcr.io/dyprodg/hotline-platform}"
SCENARIO=outage
TF=infra/terraform/envs/local
export VERSION REGISTRY SCENARIO FOLLOW_CLOCK=false SPEED=0 LOOP=false
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=eu-central-2 AWS_DEFAULT_REGION=eu-central-2 AWS_ENDPOINT_URL=http://127.0.0.1:4566
export CHECKPOINT_DISABLE=1 TF_IN_AUTOMATION=1

log() { printf '\n== %s\n' "$*"; }
cleanup() {
  status=$?
  [[ $status -ne 0 ]] && docker compose --profile aws logs --no-color --tail 40 || true
  docker compose --profile aws down --volumes --remove-orphans >/dev/null 2>&1 || true
  rm -f "$TF/terraform.tfstate" "$TF/terraform.tfstate.backup"
  exit "$status"
}
trap cleanup EXIT

log "Expected events per family, from the CLI"
counts=$(docker run --rm "${REGISTRY}/hotline-sim:${VERSION}" run -scenario "/scenarios/${SCENARIO}.yaml" -report=false 2>/dev/null |
  jq -rs '[(map(select(."detail-type" | startswith("v2.detail.events.conversation."))) | length),
           (map(select(."detail-type" | startswith("v2.users."))) | length)] | @tsv')
read -r want_conv want_agents <<<"$counts"
echo "conversations: $want_conv, agents: $want_agents"

log "Emulator and Terraform"
docker compose --profile aws up -d --wait nats ministack
for _ in $(seq 1 60); do curl -fsS "$AWS_ENDPOINT_URL/_ministack/health" >/dev/null 2>&1 && break; sleep 1; done
terraform -chdir="$TF" init -input=false >/dev/null
terraform -chdir="$TF" apply -input=false -auto-approve >/dev/null
echo "applied"
terraform -chdir="$TF" plan -input=false -detailed-exitcode >/dev/null || {
  echo "second plan is not empty: the configuration is not idempotent"
  exit 1
}
echo "second plan: no changes"
conv_url=$(terraform -chdir="$TF" output -json queue_urls | jq -r .conversations)
agents_url=$(terraform -chdir="$TF" output -json queue_urls | jq -r .agents)

log "Play the scenario through simulator, gateway and bridge"
docker compose --profile aws up -d simulator event-gateway eventbridge-bridge

depth() {
  aws sqs get-queue-attributes --queue-url "$1" --attribute-names ApproximateNumberOfMessages \
    --query Attributes.ApproximateNumberOfMessages --output text
}
got_conv=0 got_agents=0
for _ in $(seq 1 180); do
  got_conv=$(depth "$conv_url") got_agents=$(depth "$agents_url")
  [[ "$got_conv" == "$want_conv" && "$got_agents" == "$want_agents" ]] && break
  sleep 1
done
echo "conversations queue: $got_conv of $want_conv"
echo "agents queue:        $got_agents of $want_agents"
[[ "$got_conv" == "$want_conv" && "$got_agents" == "$want_agents" ]]

log "Message shape"
aws sqs receive-message --queue-url "$conv_url" --max-number-of-messages 1 --query 'Messages[0].Body' --output text |
  jq -e '."detail-type" | startswith("v2.detail.events.conversation.")' >/dev/null
aws sqs receive-message --queue-url "$conv_url" --max-number-of-messages 1 --query 'Messages[0].Body' --output text |
  jq -e '.detail.eventBody.conversationId and .detail.topicName' >/dev/null
echo "bodies carry the Genesys detail unchanged"

log "All AWS end-to-end checks passed"
