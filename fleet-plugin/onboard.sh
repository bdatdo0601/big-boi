#!/usr/bin/env bash
set -euo pipefail

# One-command 1Password onboarding wizard for Big Boi on Fleet Lighthouse.
# Discovers CloudFormation outputs + SSM parameters (or local stage secrets),
# preserves or generates session secrets, optionally creates a scoped IAM publisher user,
# and idempotently stores everything in a single 1Password item.

VAULT="FleetAgent"
ITEM="plugin-big-boi"
STAGE="prod"
REGION="us-east-1"
CREATE_IAM_USER=false
NON_INTERACTIVE=false

while [[ $# -gt 0 ]]; do
  case "$1" in
    --vault)
      VAULT="${2:?Missing vault name after --vault}"
      shift 2
      ;;
    --item)
      ITEM="${2:?Missing item title after --item}"
      shift 2
      ;;
    --stage)
      STAGE="${2:?Missing stage after --stage}"
      shift 2
      ;;
    --region)
      REGION="${2:?Missing region after --region}"
      shift 2
      ;;
    --create-iam-user)
      CREATE_IAM_USER=true
      shift
      ;;
    --non-interactive)
      NON_INTERACTIVE=true
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Big Boi 1Password Onboarding Wizard
Usage:
  ./fleet-plugin/onboard.sh [options]

Options:
  --vault <name>       1Password vault name (default: FleetAgent)
  --item <title>       1Password item title (default: plugin-big-boi)
  --stage <stage>      CDK deployment stage (default: prod)
  --region <region>    AWS region (default: us-east-1)
  --create-iam-user    Create/reuse IAM user big-boi-lighthouse-<stage>, attach publisher policy, and store access keys in 1Password
  --non-interactive    Accept discovered/existing defaults without prompting
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if ! command -v op >/dev/null 2>&1; then
  echo "Error: 1Password CLI ('op') is required. Install with: brew install 1password-cli" >&2
  exit 1
fi

echo "==> Checking 1Password authentication and vault '${VAULT}'..."
if ! op whoami >/dev/null 2>&1; then
  echo "Error: 'op whoami' failed. Sign in to 1Password desktop app/CLI or set OP_SERVICE_ACCOUNT_TOKEN." >&2
  exit 1
fi

if ! op vault get "${VAULT}" >/dev/null 2>&1; then
  echo "Error: 1Password vault '${VAULT}' not found or not accessible." >&2
  exit 1
fi

read_existing_op() {
  local field="$1"
  op read --no-newline "op://${VAULT}/${ITEM}/${field}" 2>/dev/null || true
}

ITEM_EXISTS=false
if op item get "${ITEM}" --vault "${VAULT}" >/dev/null 2>&1; then
  ITEM_EXISTS=true
  echo "==> Found existing 1Password item '${VAULT}/${ITEM}'; preserving existing secrets."
else
  echo "==> Will create 1Password item '${VAULT}/${ITEM}'."
fi

SITE_BUCKET="$(read_existing_op "site_bucket")"
DISTRIBUTION_ID="$(read_existing_op "distribution_id")"
BACKUP_BUCKET="$(read_existing_op "backup_bucket")"
MEDIA_BUCKET="$(read_existing_op "media_bucket")"
APPSYNC_HTTP_DNS="$(read_existing_op "appsync_http_dns")"
APPSYNC_REALTIME_DNS="$(read_existing_op "appsync_realtime_dns")"
APPSYNC_API_KEY="$(read_existing_op "appsync_api_key")"
INTEREST_FEED_TOKENS="$(read_existing_op "interest_feed_tokens")"
OPENROUTER_API_KEY="$(read_existing_op "openrouter_api_key")"
SESSION_SECRET="$(read_existing_op "session_secret")"
AWS_ACCESS_KEY_ID_VAL="$(read_existing_op "aws_access_key_id")"
AWS_SECRET_ACCESS_KEY_VAL="$(read_existing_op "aws_secret_access_key")"
POCKET_ID_ISSUER="$(read_existing_op "pocket_id_issuer")"
POCKET_ID_CLIENT_ID="$(read_existing_op "pocket_id_client_id")"
POCKET_ID_CLIENT_SECRET="$(read_existing_op "pocket_id_client_secret")"
GISCUS_REPO="$(read_existing_op "giscus_repo")"
GISCUS_REPO_ID="$(read_existing_op "giscus_repo_id")"
GISCUS_CATEGORY="$(read_existing_op "giscus_category")"
GISCUS_CATEGORY_ID="$(read_existing_op "giscus_category_id")"

STACK_NAME="BigBoiPublicStack-${STAGE}"
PUBLISHER_POLICY_ARN=""
INTEREST_PARAM_NAME="/big-boi/${STAGE}/interest-feed-tokens"

if command -v aws >/dev/null 2>&1 && aws sts get-caller-identity --region "${REGION}" >/dev/null 2>&1; then
  echo "==> Discovering CloudFormation outputs from ${STACK_NAME} (${REGION})..."
  CFN_JSON="$(aws cloudformation describe-stacks --stack-name "${STACK_NAME}" --region "${REGION}" --output json 2>/dev/null || true)"
  if [[ -n "${CFN_JSON}" ]]; then
    read_cfn_output() {
      local key="$1"
      node -e '
        const data = JSON.parse(process.argv[1]);
        const outputs = (data.Stacks && data.Stacks[0] && data.Stacks[0].Outputs) || [];
        const match = outputs.find((o) => o.OutputKey === process.argv[2]);
        process.stdout.write(match && match.OutputValue ? String(match.OutputValue) : "");
      ' "${CFN_JSON}" "${key}"
    }

    SITE_BUCKET="${SITE_BUCKET:-$(read_cfn_output "PublicSiteBucketName")}"
    DISTRIBUTION_ID="${DISTRIBUTION_ID:-$(read_cfn_output "DistributionId")}"
    BACKUP_BUCKET="${BACKUP_BUCKET:-$(read_cfn_output "BackupBucketName")}"
    MEDIA_BUCKET="${MEDIA_BUCKET:-$(read_cfn_output "MediaBucketName")}"
    APPSYNC_HTTP_DNS="${APPSYNC_HTTP_DNS:-$(read_cfn_output "AppSyncEventsHttpDns")}"
    APPSYNC_REALTIME_DNS="${APPSYNC_REALTIME_DNS:-$(read_cfn_output "AppSyncEventsRealtimeDns")}"
    APPSYNC_API_KEY="${APPSYNC_API_KEY:-$(read_cfn_output "AppSyncEventsApiKey")}"
    PUBLISHER_POLICY_ARN="$(read_cfn_output "LighthousePublisherPolicyArn")"
    CFN_INTEREST_PARAM="$(read_cfn_output "InterestFeedTokensParamName")"
    if [[ -n "${CFN_INTEREST_PARAM}" ]]; then
      INTEREST_PARAM_NAME="${CFN_INTEREST_PARAM}"
    fi
  fi

  if [[ -z "${INTEREST_FEED_TOKENS}" ]]; then
    SSM_FEED_TOKENS="$(aws ssm get-parameter --name "${INTEREST_PARAM_NAME}" --with-decryption --region "${REGION}" --query "Parameter.Value" --output text 2>/dev/null || true)"
    if [[ -n "${SSM_FEED_TOKENS}" && "${SSM_FEED_TOKENS}" != "UNCONFIGURED" && "${SSM_FEED_TOKENS}" != "None" ]]; then
      INTEREST_FEED_TOKENS="${SSM_FEED_TOKENS}"
    fi
  fi
else
  echo "  [info] AWS CLI not authenticated or unavailable; skipping live AWS discovery."
fi

SECRETS_FALLBACK_FILE="${HOME}/.local/share/big-boi/${STAGE}-secrets.env"
if [[ -f "${SECRETS_FALLBACK_FILE}" ]]; then
  echo "==> Checking fallback secrets file ${SECRETS_FALLBACK_FILE}..."
  while IFS= read -r raw_line || [[ -n "${raw_line}" ]]; do
    line="${raw_line#"${raw_line%%[![:space:]]*}"}"
    [[ -z "${line}" || "${line}" == \#* || "${line}" != *=* ]] && continue
    k="${line%%=*}"
    v="${line#*=}"
    v="${v#\"}"
    v="${v%\"}"
    case "${k}" in
      BIGBOI_OPENROUTER_API_KEY)
        OPENROUTER_API_KEY="${OPENROUTER_API_KEY:-${v}}"
        ;;
      BIGBOI_APPSYNC_API_KEY)
        APPSYNC_API_KEY="${APPSYNC_API_KEY:-${v}}"
        ;;
      BIGBOI_SESSION_SECRET)
        SESSION_SECRET="${SESSION_SECRET:-${v}}"
        ;;
    esac
  done < "${SECRETS_FALLBACK_FILE}"
fi

SITE_BUCKET="${SITE_BUCKET:-big-public-site-${STAGE}}"
BACKUP_BUCKET="${BACKUP_BUCKET:-big-private-backup-${STAGE}}"
MEDIA_BUCKET="${MEDIA_BUCKET:-big-media-${STAGE}}"
FLEET_DOMAIN_VALUE="${FLEET_DOMAIN:-fleet.example.com}"
POCKET_ID_ISSUER="${POCKET_ID_ISSUER:-https://auth.${FLEET_DOMAIN_VALUE}}"
POCKET_ID_CLIENT_ID="${POCKET_ID_CLIENT_ID:-big-boi-studio}"

if [[ -z "${SESSION_SECRET}" ]]; then
  if command -v openssl >/dev/null 2>&1; then
    SESSION_SECRET="$(openssl rand -hex 32)"
  else
    SESSION_SECRET="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("hex"))')"
  fi
  echo "==> Generated new 32-byte BIGBOI_SESSION_SECRET."
fi

provision_iam_user() {
  local iam_user="fleet-plugin-big-boi-${STAGE}"
  local policy_arn="${PUBLISHER_POLICY_ARN}"

  if [[ -z "${policy_arn}" ]]; then
    local account_id
    account_id="$(aws sts get-caller-identity --query Account --output text --region "${REGION}")"
    policy_arn="arn:aws:iam::${account_id}:policy/BigBoiLighthousePublisherPolicy-${STAGE}"
  fi

  echo "==> Ensuring IAM user '${iam_user}' exists with policy ${policy_arn}..."
  if ! aws iam get-user --user-name "${iam_user}" >/dev/null 2>&1; then
    aws iam create-user --user-name "${iam_user}" >/dev/null
  fi
  aws iam attach-user-policy --user-name "${iam_user}" --policy-arn "${policy_arn}"

  local keys_json
  keys_json="$(aws iam list-access-keys --user-name "${iam_user}" --output json)"
  local existing_ids
  existing_ids="$(node -e 'const d = JSON.parse(process.argv[1]); process.stdout.write((d.AccessKeyMetadata || []).map((k) => k.AccessKeyId).join("\n"));' "${keys_json}")"
  local key_count
  key_count="$(node -e 'const d = JSON.parse(process.argv[1]); process.stdout.write(String((d.AccessKeyMetadata || []).length));' "${keys_json}")"

  if [[ -n "${AWS_ACCESS_KEY_ID_VAL}" && -n "${AWS_SECRET_ACCESS_KEY_VAL}" ]] && printf '%s\n' "${existing_ids}" | grep -Fxq "${AWS_ACCESS_KEY_ID_VAL}"; then
    echo "  [ok] Preserving existing IAM access key ${AWS_ACCESS_KEY_ID_VAL} already stored in 1Password."
    return
  fi

  if [[ "${key_count}" -ge 2 ]]; then
    echo "Error: IAM user ${iam_user} already has ${key_count} access keys ($(printf '%s' "${existing_ids}" | tr '\n' ' ')). Delete a stale key before creating a new one." >&2
    exit 1
  fi

  local key_json
  key_json="$(aws iam create-access-key --user-name "${iam_user}" --output json)"
  AWS_ACCESS_KEY_ID_VAL="$(node -e 'process.stdout.write(JSON.parse(process.argv[1]).AccessKey.AccessKeyId)' "${key_json}")"
  AWS_SECRET_ACCESS_KEY_VAL="$(node -e 'process.stdout.write(JSON.parse(process.argv[1]).AccessKey.SecretAccessKey)' "${key_json}")"
  echo "  [ok] Created IAM access key for ${iam_user} (will store directly in 1Password without printing)."
}

if [[ "${CREATE_IAM_USER}" == "true" ]]; then
  provision_iam_user
fi

prompt_value() {
  local label="$1"
  local current="$2"
  local reply=""
  read -r -p "${label} [${current}]: " reply
  if [[ -n "${reply}" ]]; then
    printf '%s' "${reply}"
  else
    printf '%s' "${current}"
  fi
}

prompt_secret() {
  local label="$1"
  local current="$2"
  local status_hint="unset"
  [[ -n "${current}" ]] && status_hint="keep existing"
  local reply=""
  read -r -s -p "${label} (${status_hint}; Enter to keep): " reply
  echo ""
  if [[ -n "${reply}" ]]; then
    printf '%s' "${reply}"
  else
    printf '%s' "${current}"
  fi
}

if [[ "${NON_INTERACTIVE}" != "true" ]]; then
  echo ""
  echo "==> Optional integration settings (press Enter to accept defaults):"
  POCKET_ID_ISSUER="$(prompt_value "Pocket ID Issuer URL" "${POCKET_ID_ISSUER}")"
  POCKET_ID_CLIENT_ID="$(prompt_value "Pocket ID Client ID" "${POCKET_ID_CLIENT_ID}")"
  POCKET_ID_CLIENT_SECRET="$(prompt_secret "Pocket ID Client Secret (blank for public PKCE)" "${POCKET_ID_CLIENT_SECRET}")"

  if [[ -z "${AWS_ACCESS_KEY_ID_VAL}" && "${CREATE_IAM_USER}" != "true" ]] && command -v aws >/dev/null 2>&1 && aws sts get-caller-identity --region "${REGION}" >/dev/null 2>&1; then
    local_create_iam=""
    read -r -p "Create/attach scoped IAM user big-boi-lighthouse-${STAGE} and store access keys in 1Password? [y/N]: " local_create_iam
    if [[ "${local_create_iam}" =~ ^[Yy]$ ]]; then
      provision_iam_user
    fi
  fi

  if [[ -z "${AWS_ACCESS_KEY_ID_VAL}" ]]; then
    AWS_ACCESS_KEY_ID_VAL="$(prompt_value "AWS Access Key ID (optional if lighthouse uses aws profile)" "${AWS_ACCESS_KEY_ID_VAL}")"
    if [[ -n "${AWS_ACCESS_KEY_ID_VAL}" ]]; then
      AWS_SECRET_ACCESS_KEY_VAL="$(prompt_secret "AWS Secret Access Key" "${AWS_SECRET_ACCESS_KEY_VAL}")"
    fi
  fi

  GISCUS_REPO="$(prompt_value "Giscus GitHub Repo (owner/repo, optional)" "${GISCUS_REPO}")"
  if [[ -n "${GISCUS_REPO}" ]]; then
    GISCUS_REPO_ID="$(prompt_value "Giscus Repo ID" "${GISCUS_REPO_ID}")"
    GISCUS_CATEGORY="$(prompt_value "Giscus Category" "${GISCUS_CATEGORY:-Announcements}")"
    GISCUS_CATEGORY_ID="$(prompt_value "Giscus Category ID" "${GISCUS_CATEGORY_ID}")"
  fi
fi

ARGS=()
add_field() {
  local key="$1"
  local kind="$2"
  local value="$3"
  if [[ -n "${value}" ]]; then
    ARGS+=("${key}[${kind}]=${value}")
  fi
}

add_field "session_secret" "password" "${SESSION_SECRET}"
add_field "appsync_api_key" "password" "${APPSYNC_API_KEY}"
add_field "interest_feed_tokens" "password" "${INTEREST_FEED_TOKENS}"
add_field "openrouter_api_key" "password" "${OPENROUTER_API_KEY}"
add_field "aws_access_key_id" "text" "${AWS_ACCESS_KEY_ID_VAL}"
add_field "aws_secret_access_key" "password" "${AWS_SECRET_ACCESS_KEY_VAL}"
add_field "pocket_id_client_secret" "password" "${POCKET_ID_CLIENT_SECRET}"

add_field "site_bucket" "text" "${SITE_BUCKET}"
add_field "distribution_id" "text" "${DISTRIBUTION_ID}"
add_field "backup_bucket" "text" "${BACKUP_BUCKET}"
add_field "media_bucket" "text" "${MEDIA_BUCKET}"
add_field "appsync_http_dns" "text" "${APPSYNC_HTTP_DNS}"
add_field "appsync_realtime_dns" "text" "${APPSYNC_REALTIME_DNS}"
add_field "pocket_id_issuer" "text" "${POCKET_ID_ISSUER}"
add_field "pocket_id_client_id" "text" "${POCKET_ID_CLIENT_ID}"
add_field "giscus_repo" "text" "${GISCUS_REPO}"
add_field "giscus_repo_id" "text" "${GISCUS_REPO_ID}"
add_field "giscus_category" "text" "${GISCUS_CATEGORY}"
add_field "giscus_category_id" "text" "${GISCUS_CATEGORY_ID}"

echo "==> Saving item '${VAULT}/${ITEM}' in 1Password..."
if [[ "${ITEM_EXISTS}" == "true" ]]; then
  op item edit "${ITEM}" --vault "${VAULT}" "${ARGS[@]}" >/dev/null
else
  op item create --category="API Credential" --vault "${VAULT}" --title "${ITEM}" "${ARGS[@]}" >/dev/null
fi

echo ""
echo "=================================================================="
echo "  1Password item ready: op://${VAULT}/${ITEM}"
echo "=================================================================="
echo "Next on your Fleet Lighthouse:"
echo "  1) If not already configured, push your scoped ${VAULT} service account token:"
echo "       fleet assistant op-setup --op-ref \"op://Private/${VAULT} Service Account/credential\""
echo "  2) Install or update the Fleet plugin:"
echo "       fleet plugin install --setup github:bdatdo0601/big-boi"
echo "       # Or from a local repo checkout:"
echo "       ./fleet-plugin/install.sh --bootstrap --with-1password --op-vault \"${VAULT}\" --op-item \"${ITEM}\""
echo "       ./fleet-plugin/bin/run-with-op.sh ./bin/big-boi doctor"
echo "  3) Private Studio & Interest RSS/JSON feeds:"
echo "       Studio: https://bigboi.${FLEET_DOMAIN_VALUE}"
echo "       Private Interest RSS/JSON token: op://${VAULT}/${ITEM}/interest_feed_tokens"
