#!/usr/bin/env bash
set -euo pipefail

# Provisions end-to-end Gmail Pub/Sub push notifications for Big Boi:
#   1. Redeploys the Fleet Event Inbox CloudFormation stack (adds POST /in/{token}/{source}).
#   2. Enables GCP Pub/Sub & IAM APIs, creates the Pub/Sub topic, and grants Gmail publisher IAM.
#   3. Creates a GCP service account for OIDC push auth and grants Pub/Sub token-creator IAM.
#   4. Creates or updates the Pub/Sub Push subscription targeting https://<inbox-domain>/in/<token>/gsuite.
#   5. Configures google_pubsub_topic, google_pubsub_audience, and google_pubsub_service_account on big-boi.
#   6. Restarts big-boi so StartWatchSupervisor registers Gmail users.watch immediately.

GCP_PROJECT="${GCP_PROJECT:-}"
TOPIC_NAME="${PUBSUB_TOPIC_NAME:-big-boi-gmail-push}"
SUB_NAME="${PUBSUB_SUBSCRIPTION_NAME:-big-boi-gmail-push-sub}"
SA_NAME="${PUBSUB_SA_NAME:-big-boi-gmail-push}"
INBOX_DOMAIN="${INBOX_DOMAIN:-}"
INBOX_TOKEN="${INBOX_TOKEN:-}"
INBOX_STACK="${INBOX_STACK:-fleet-inbox}"
AWS_REGION="${AWS_REGION:-}"
AWS_PROFILE="${AWS_PROFILE:-}"
ROUTE53_ZONE_ID="${ROUTE53_ZONE_ID:-}"
OIDC_AUDIENCE="${GOOGLE_PUBSUB_AUDIENCE:-}"
OP_VAULT="${OP_VAULT:-}"
OP_ITEM="${OP_ITEM:-}"

SKIP_INBOX_DEPLOY=false
SKIP_PLUGIN_SETUP=false
SKIP_RESTART=false
DRY_RUN=false

usage() {
  cat <<'EOF'
Usage: scripts/setup-gmail-push.sh [options]

Automates GCP Pub/Sub + Fleet Event Inbox + Big Boi secret setup for real-time Gmail push.

Options:
  --gcp-project ID        GCP project ID (default: gcloud config get-value project)
  --topic NAME            Pub/Sub topic short name (default: big-boi-gmail-push)
  --subscription NAME     Pub/Sub subscription name (default: big-boi-gmail-push-sub)
  --service-account NAME  GCP service account short name for OIDC push auth (default: big-boi-gmail-push)
  --inbox-domain HOST     Fleet inbox hostname (auto-detected from AWS stack DomainName output if omitted)
  --inbox-token TOKEN     Fleet inbox secret path token (auto-detected from AWS Lambda INGEST_TOKEN if omitted)
  --inbox-stack NAME      Fleet inbox CloudFormation stack name (default: fleet-inbox)
  --aws-region REGION     AWS region (default: AWS_REGION, fleet events inbox-status, aws configure get region, or us-east-1)
  --aws-profile PROFILE   Optional AWS CLI profile
  --zone-id ID            Optional Route 53 hosted zone ID for fleet events inbox-deploy
  --audience URL          Expected OIDC aud claim (default: https://<inbox-domain>/gsuite-push)
  --vault NAME            Optional 1Password vault override for fleet plugin setup
  --item TITLE            Optional 1Password item override for fleet plugin setup
  --skip-inbox-deploy     Skip running fleet events inbox-deploy
  --skip-plugin-setup     Skip running fleet plugin setup big-boi (print values instead)
  --skip-restart          Skip running fleet plugin restart big-boi
  --dry-run               Print planned commands without mutating AWS, GCP, or Fleet
  -h, --help              Show this help message
EOF
}

require_arg() {
  if [[ $# -lt 2 || -z "${2}" ]]; then
    echo "Error: $1 requires a non-empty argument" >&2
    exit 1
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --gcp-project)
      require_arg "$1" "${2:-}"
      GCP_PROJECT="$2"
      shift 2
      ;;
    --topic)
      require_arg "$1" "${2:-}"
      TOPIC_NAME="$2"
      shift 2
      ;;
    --subscription)
      require_arg "$1" "${2:-}"
      SUB_NAME="$2"
      shift 2
      ;;
    --service-account)
      require_arg "$1" "${2:-}"
      SA_NAME="$2"
      shift 2
      ;;
    --inbox-domain)
      require_arg "$1" "${2:-}"
      INBOX_DOMAIN="$2"
      shift 2
      ;;
    --inbox-token)
      require_arg "$1" "${2:-}"
      INBOX_TOKEN="$2"
      shift 2
      ;;
    --inbox-stack)
      require_arg "$1" "${2:-}"
      INBOX_STACK="$2"
      shift 2
      ;;
    --aws-region)
      require_arg "$1" "${2:-}"
      AWS_REGION="$2"
      shift 2
      ;;
    --aws-profile)
      require_arg "$1" "${2:-}"
      AWS_PROFILE="$2"
      shift 2
      ;;
    --zone-id)
      require_arg "$1" "${2:-}"
      ROUTE53_ZONE_ID="$2"
      shift 2
      ;;
    --audience)
      require_arg "$1" "${2:-}"
      OIDC_AUDIENCE="$2"
      shift 2
      ;;
    --vault)
      require_arg "$1" "${2:-}"
      OP_VAULT="$2"
      shift 2
      ;;
    --item)
      require_arg "$1" "${2:-}"
      OP_ITEM="$2"
      shift 2
      ;;
    --skip-inbox-deploy)
      SKIP_INBOX_DEPLOY=true
      shift
      ;;
    --skip-plugin-setup)
      SKIP_PLUGIN_SETUP=true
      shift
      ;;
    --skip-restart)
      SKIP_RESTART=true
      shift
      ;;
    --dry-run)
      DRY_RUN=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Error: unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

require_cmd() {
  local bin="$1"
  if ! command -v "${bin}" >/dev/null 2>&1; then
    if [[ "${DRY_RUN}" == "true" ]]; then
      echo "Warning: ${bin} not found in PATH (continuing because --dry-run is enabled)" >&2
    else
      echo "Error: required command '${bin}' not found in PATH" >&2
      exit 1
    fi
  fi
}

mask_token() {
  local text="$1"
  if [[ -n "${INBOX_TOKEN}" ]]; then
    text="${text//${INBOX_TOKEN}/<redacted-inbox-token>}"
  fi
  printf '%s' "${text}"
}

run_cmd() {
  if [[ "${DRY_RUN}" == "true" ]]; then
    local formatted=""
    local arg
    for arg in "$@"; do
      formatted+=" $(printf '%q' "$(mask_token "${arg}")")"
    done
    echo "  [dry-run]${formatted}"
    return 0
  fi
  "$@"
}

run_cmd_quiet() {
  if [[ "${DRY_RUN}" == "true" ]]; then
    run_cmd "$@"
    return 0
  fi
  "$@" >/dev/null
}

aws_cmd() {
  local args=("$@")
  if [[ -n "${AWS_PROFILE}" ]]; then
    args+=(--profile "${AWS_PROFILE}")
  fi
  aws "${args[@]}"
}

require_cmd gcloud
require_cmd fleet

if [[ -z "${GCP_PROJECT}" ]] && command -v gcloud >/dev/null 2>&1; then
  GCP_PROJECT="$(gcloud config get-value project 2>/dev/null || true)"
  if [[ "${GCP_PROJECT}" == "(unset)" ]]; then
    GCP_PROJECT=""
  fi
fi
if [[ -z "${GCP_PROJECT}" ]]; then
  echo "Error: GCP project is required. Pass --gcp-project <id> or run 'gcloud config set project <id>'." >&2
  exit 1
fi

if [[ -z "${AWS_REGION}" ]] && command -v fleet >/dev/null 2>&1; then
  AWS_REGION="$(fleet events inbox-status --json 2>/dev/null | sed -n 's/.*"aws_region"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)"
fi
if [[ -z "${AWS_REGION}" ]] && command -v aws >/dev/null 2>&1; then
  AWS_REGION="$(aws_cmd configure get region 2>/dev/null || true)"
fi
if [[ -z "${AWS_REGION}" ]]; then
  AWS_REGION="us-east-1"
fi

if [[ -z "${INBOX_DOMAIN}" || -z "${INBOX_TOKEN}" ]]; then
  if [[ "${DRY_RUN}" == "false" ]] || command -v aws >/dev/null 2>&1; then
    require_cmd aws
    if [[ -z "${INBOX_DOMAIN}" ]]; then
      INBOX_DOMAIN="$(aws_cmd cloudformation describe-stacks \
        --region "${AWS_REGION}" \
        --stack-name "${INBOX_STACK}" \
        --query "Stacks[0].Outputs[?OutputKey=='DomainName'].OutputValue | [0]" \
        --output text 2>/dev/null || true)"
      if [[ "${INBOX_DOMAIN}" == "None" ]]; then
        INBOX_DOMAIN=""
      fi
    fi
    if [[ -z "${INBOX_TOKEN}" ]]; then
      LAMBDA_ARN="$(aws_cmd cloudformation describe-stack-resources \
        --region "${AWS_REGION}" \
        --stack-name "${INBOX_STACK}" \
        --logical-resource-id "InboxIngestFunction" \
        --query "StackResources[0].PhysicalResourceId" \
        --output text 2>/dev/null || true)"
      if [[ -n "${LAMBDA_ARN}" && "${LAMBDA_ARN}" != "None" ]]; then
        INBOX_TOKEN="$(aws_cmd lambda get-function-configuration \
          --region "${AWS_REGION}" \
          --function-name "${LAMBDA_ARN}" \
          --query "Environment.Variables.INGEST_TOKEN" \
          --output text 2>/dev/null || true)"
        if [[ "${INBOX_TOKEN}" == "None" ]]; then
          INBOX_TOKEN=""
        fi
      fi
    fi
    if [[ -z "${INBOX_TOKEN}" ]]; then
      API_ID="$(aws_cmd cloudformation describe-stacks \
        --region "${AWS_REGION}" \
        --stack-name "${INBOX_STACK}" \
        --query "Stacks[0].Outputs[?OutputKey=='ApiId'].OutputValue | [0]" \
        --output text 2>/dev/null || true)"
      if [[ -n "${API_ID}" && "${API_ID}" != "None" ]]; then
        INBOX_TOKEN="$(aws_cmd apigatewayv2 get-routes \
          --region "${AWS_REGION}" \
          --api-id "${API_ID}" \
          --query "Items[*].RouteKey" \
          --output text 2>/dev/null | tr '\t' '\n' | awk -F/ '
            $2 == "in" && length($3) >= 16 && $3 !~ /[{}]/ { print $3; exit }
          ' || true)"
      fi
    fi
  fi
fi

if [[ -z "${INBOX_DOMAIN}" ]]; then
  echo "Error: could not resolve --inbox-domain from stack '${INBOX_STACK}' in region '${AWS_REGION}'. Pass --aws-region <region> or --inbox-domain <host>." >&2
  exit 1
fi
if [[ -z "${INBOX_TOKEN}" ]]; then
  echo "Error: could not resolve --inbox-token from stack '${INBOX_STACK}' in region '${AWS_REGION}'. Pass --aws-region <region> or --inbox-token <token>." >&2
  exit 1
fi

INBOX_DOMAIN="${INBOX_DOMAIN#https://}"
INBOX_DOMAIN="${INBOX_DOMAIN#http://}"
INBOX_DOMAIN="${INBOX_DOMAIN%/}"

PUSH_ENDPOINT="https://${INBOX_DOMAIN}/in/${INBOX_TOKEN}/gsuite"
if [[ -z "${OIDC_AUDIENCE}" ]]; then
  OIDC_AUDIENCE="https://${INBOX_DOMAIN}/gsuite-push"
fi
TOPIC_FULL="projects/${GCP_PROJECT}/topics/${TOPIC_NAME}"
SA_EMAIL="${SA_NAME}@${GCP_PROJECT}.iam.gserviceaccount.com"

echo "==> Step 1: Fleet Event Inbox stack (${INBOX_STACK} in ${AWS_REGION})"
if [[ "${SKIP_INBOX_DEPLOY}" == "true" ]]; then
  echo "  [skip] --skip-inbox-deploy set"
else
  require_cmd aws
  DEPLOY_ARGS=(
    events inbox-deploy
    --domain "${INBOX_DOMAIN}"
    --region "${AWS_REGION}"
    --stack "${INBOX_STACK}"
    --token "${INBOX_TOKEN}"
  )
  if [[ -n "${ROUTE53_ZONE_ID}" ]]; then
    DEPLOY_ARGS+=(--zone-id "${ROUTE53_ZONE_ID}")
  fi
  if [[ -n "${AWS_PROFILE}" ]]; then
    DEPLOY_ARGS+=(--profile "${AWS_PROFILE}")
  fi
  run_cmd fleet "${DEPLOY_ARGS[@]}"
fi

echo "==> Step 2: Enabling GCP Pub/Sub and IAM APIs in ${GCP_PROJECT}"
run_cmd gcloud services enable pubsub.googleapis.com iam.googleapis.com --project "${GCP_PROJECT}"

echo "==> Step 3: Creating Pub/Sub topic ${TOPIC_NAME} and binding Gmail publisher IAM"
if [[ "${DRY_RUN}" == "true" ]] || ! gcloud pubsub topics describe "${TOPIC_NAME}" --project "${GCP_PROJECT}" >/dev/null 2>&1; then
  run_cmd gcloud pubsub topics create "${TOPIC_NAME}" --project "${GCP_PROJECT}"
else
  echo "  [ok] Pub/Sub topic already exists: ${TOPIC_FULL}"
fi
run_cmd_quiet gcloud pubsub topics add-iam-policy-binding "${TOPIC_NAME}" \
  --project "${GCP_PROJECT}" \
  --member "serviceAccount:gmail-api-push@system.gserviceaccount.com" \
  --role "roles/pubsub.publisher"

echo "==> Step 4: Creating OIDC push service account ${SA_EMAIL}"
if [[ "${DRY_RUN}" == "true" ]] || ! gcloud iam service-accounts describe "${SA_EMAIL}" --project "${GCP_PROJECT}" >/dev/null 2>&1; then
  run_cmd gcloud iam service-accounts create "${SA_NAME}" \
    --project "${GCP_PROJECT}" \
    --display-name "Big Boi Gmail Pub/Sub Push"
else
  echo "  [ok] Service account already exists: ${SA_EMAIL}"
fi

PROJECT_NUMBER=""
if command -v gcloud >/dev/null 2>&1; then
  PROJECT_NUMBER="$(gcloud projects describe "${GCP_PROJECT}" --format='value(projectNumber)' 2>/dev/null || true)"
fi
if [[ -z "${PROJECT_NUMBER}" ]]; then
  if [[ "${DRY_RUN}" == "true" ]]; then
    PROJECT_NUMBER="<project-number>"
  else
    echo "Error: failed to look up projectNumber for GCP project '${GCP_PROJECT}'" >&2
    exit 1
  fi
fi

run_cmd_quiet gcloud iam service-accounts add-iam-policy-binding "${SA_EMAIL}" \
  --project "${GCP_PROJECT}" \
  --member "serviceAccount:service-${PROJECT_NUMBER}@gcp-sa-pubsub.iam.gserviceaccount.com" \
  --role "roles/iam.serviceAccountTokenCreator"

echo "==> Step 5: Creating or updating Pub/Sub Push subscription ${SUB_NAME}"
if [[ "${DRY_RUN}" == "false" ]] && gcloud pubsub subscriptions describe "${SUB_NAME}" --project "${GCP_PROJECT}" >/dev/null 2>&1; then
  run_cmd gcloud pubsub subscriptions modify-push-config "${SUB_NAME}" \
    --project "${GCP_PROJECT}" \
    --push-endpoint="${PUSH_ENDPOINT}" \
    --push-auth-service-account="${SA_EMAIL}" \
    --push-auth-token-audience="${OIDC_AUDIENCE}"
else
  run_cmd gcloud pubsub subscriptions create "${SUB_NAME}" \
    --project "${GCP_PROJECT}" \
    --topic="${TOPIC_NAME}" \
    --push-endpoint="${PUSH_ENDPOINT}" \
    --push-auth-service-account="${SA_EMAIL}" \
    --push-auth-token-audience="${OIDC_AUDIENCE}" \
    --ack-deadline=20 \
    --message-retention-duration=1d
fi

echo "==> Step 6: Configuring Big Boi plugin secrets in Fleet"
if [[ "${SKIP_PLUGIN_SETUP}" == "true" ]]; then
  echo "  [skip] --skip-plugin-setup set"
else
  SETUP_ARGS=(plugin setup --non-interactive)
  if [[ -n "${OP_VAULT}" ]]; then
    SETUP_ARGS+=(--vault "${OP_VAULT}")
  fi
  if [[ -n "${OP_ITEM}" ]]; then
    SETUP_ARGS+=(--item "${OP_ITEM}")
  fi
  SETUP_ARGS+=(
    --set "google_pubsub_topic=${TOPIC_FULL}"
    --set "google_pubsub_audience=${OIDC_AUDIENCE}"
    --set "google_pubsub_service_account=${SA_EMAIL}"
    big-boi
  )
  run_cmd fleet "${SETUP_ARGS[@]}"
fi

echo "==> Step 7: Restarting big-boi plugin service"
if [[ "${SKIP_RESTART}" == "true" ]]; then
  echo "  [skip] --skip-restart set"
else
  run_cmd fleet plugin restart big-boi
fi

echo
echo "Gmail Pub/Sub push setup complete:"
echo "  Pub/Sub Topic:        ${TOPIC_FULL}"
echo "  Pub/Sub Subscription: projects/${GCP_PROJECT}/subscriptions/${SUB_NAME}"
echo "  Push Endpoint:        https://${INBOX_DOMAIN}/in/<redacted-inbox-token>/gsuite"
echo "  OIDC Audience:        ${OIDC_AUDIENCE}"
echo "  OIDC Service Account: ${SA_EMAIL}"
echo
echo "Next: open Studio -> Integrations or POST /api/integrations/gsuite/watch/renew to verify active Gmail watches."
