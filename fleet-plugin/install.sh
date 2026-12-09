#!/usr/bin/env bash
set -euo pipefail

# Smooth one-command onboarding installer for Big Boi on Fleet Lighthouse.
# Usage:
#   ./fleet-plugin/install.sh [--bootstrap] [--with-1password] [--op-vault Fleet-Agent] [--op-item Big-Boi-Prod] [--backup-bucket big-private-backup-prod] [--update-config] [--no-load]

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
BACKUP_BUCKET="${BIGBOI_BACKUP_BUCKET:-big-private-backup-prod}"
BOOTSTRAP=false
LOAD_LAUNCHD=true
UPDATE_CONFIG=false
OP_MODE="auto"
OP_VAULT="${BIGBOI_OP_VAULT:-Fleet-Agent}"
OP_ITEM="${BIGBOI_OP_ITEM:-Big-Boi-Prod}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bootstrap)
      BOOTSTRAP=true
      shift
      ;;
    --backup-bucket)
      BACKUP_BUCKET="${2:?Missing bucket name after --backup-bucket}"
      shift 2
      ;;
    --with-1password)
      OP_MODE="on"
      shift
      ;;
    --no-1password)
      OP_MODE="off"
      shift
      ;;
    --op-vault)
      OP_VAULT="${2:?Missing vault name after --op-vault}"
      shift 2
      ;;
    --op-item)
      OP_ITEM="${2:?Missing item title after --op-item}"
      shift 2
      ;;
    --update-config)
      UPDATE_CONFIG=true
      shift
      ;;
    --no-load)
      LOAD_LAUNCHD=false
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Big Boi Fleet Lighthouse Installer
Usage:
  ./fleet-plugin/install.sh [options]

Options:
  --bootstrap              Download bootstrap bigboi.db and media from private S3 backup bucket
  --backup-bucket <name>   Private S3 backup bucket (default: big-private-backup-prod)
  --with-1password         Write op:// and op-optional:// references into ~/.config/big-boi/config.env (auto-enabled when ~/.fleet/op-service-account.token exists)
  --no-1password           Disable 1Password ref generation in config.env
  --op-vault <name>        1Password vault name (default: Fleet-Agent)
  --op-item <title>        1Password item title (default: Big-Boi-Prod)
  --update-config          Overwrite ~/.config/big-boi/config.env even if it already exists
  --no-load                Install files without calling launchctl bootstrap/load
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

DATA_DIR="${HOME}/.local/share/big-boi"
CONFIG_DIR="${HOME}/.config/big-boi"
PLUGIN_DST="${HOME}/.fleet/plugins/big-boi"
SKILL_DST="${HOME}/.local/share/fleet/skills/big-boi"
PLIST_DST="${HOME}/Library/LaunchAgents/io.github.bdatdo0601.big-boi.plist"
LITESTREAM_PLIST_DST="${HOME}/Library/LaunchAgents/io.github.bdatdo0601.big-boi-litestream.plist"
OBSIDIAN_POSTS="${BIGBOI_OBSIDIAN_POSTS_DIR:-${DATA_DIR}/obsidian/posts}"
OBSIDIAN_DOCS="${BIGBOI_OBSIDIAN_DOCS_DIR:-${DATA_DIR}/obsidian/docs}"
OP_TOKEN_FILE="${HOME}/.fleet/op-service-account.token"

if [[ "${OP_MODE}" == "auto" ]]; then
  if [[ -f "${OP_TOKEN_FILE}" || -n "${OP_SERVICE_ACCOUNT_TOKEN:-}" ]]; then
    OP_MODE="on"
  else
    OP_MODE="off"
  fi
fi

echo "==> Checking prerequisites..."
NODE_BIN="$(command -v node || true)"
if [[ -z "${NODE_BIN}" ]]; then
  echo "Error: node (>=22) is required." >&2
  exit 1
fi

for optional_cmd in aws pnpm typst litestream op; do
  if ! command -v "${optional_cmd}" >/dev/null 2>&1; then
    case "${optional_cmd}" in
      typst|litestream)
        echo "  [warn] '${optional_cmd}' not found (install with: brew install ${optional_cmd})"
        ;;
      op)
        echo "  [warn] 'op' (1Password CLI) not found (install with: brew install 1password-cli)"
        ;;
      *)
        echo "  [warn] '${optional_cmd}' not found in PATH"
        ;;
    esac
  else
    echo "  [ok] ${optional_cmd}: $(command -v "${optional_cmd}")"
  fi
done

if [[ "${OP_MODE}" == "on" && ! -f "${OP_TOKEN_FILE}" && -z "${OP_SERVICE_ACCOUNT_TOKEN:-}" ]]; then
  echo "  [warn] 1Password mode enabled, but ${OP_TOKEN_FILE} is missing."
  echo "         Run on your Mac: fleet assistant op-setup --op-ref \"op://Private/${OP_VAULT} Service Account/credential\""
fi

mkdir -p \
  "${DATA_DIR}/media" \
  "${OBSIDIAN_POSTS}" \
  "${OBSIDIAN_DOCS}" \
  "${CONFIG_DIR}" \
  "${PLUGIN_DST}" \
  "${SKILL_DST}" \
  "${HOME}/Library/LaunchAgents" \
  "${HOME}/Library/Logs"

if [[ ! -d "${REPO_DIR}/packages/daemon/dist" || ! -d "${REPO_DIR}/packages/studio/dist" ]]; then
  if command -v pnpm >/dev/null 2>&1; then
    echo "==> Building workspace packages..."
    (cd "${REPO_DIR}" && pnpm install --frozen-lockfile && pnpm build)
  else
    echo "  [warn] dist directories missing and pnpm not found; build before starting daemon."
  fi
fi

ENV_FILE="${CONFIG_DIR}/config.env"
if [[ ! -f "${ENV_FILE}" || "${UPDATE_CONFIG}" == "true" ]]; then
  if [[ "${OP_MODE}" == "on" ]]; then
    cat > "${ENV_FILE}" <<EOF
# Big Boi Lighthouse Daemon Configuration (1Password mode; zero plaintext secrets on disk)
BIGBOI_HOST=127.0.0.1
BIGBOI_PORT=7810
BIGBOI_DATA_DIR=${DATA_DIR}
BIGBOI_OBSIDIAN_POSTS_DIR=${OBSIDIAN_POSTS}
BIGBOI_OBSIDIAN_DOCS_DIR=${OBSIDIAN_DOCS}
BIGBOI_STUDIO_DIST_DIR=${REPO_DIR}/packages/studio/dist
BIGBOI_WEB_PACKAGE_DIR=${REPO_DIR}/packages/web
AWS_REGION=us-east-1

# Public AWS Stack (BigBoiPublicStack-prod)
BIGBOI_SITE_BUCKET=big-public-site-prod
BIGBOI_DISTRIBUTION_ID=E27S979RGN208F
BIGBOI_BACKUP_BUCKET=${BACKUP_BUCKET}
BIGBOI_INGEST_QUEUE_URL=https://sqs.us-east-1.amazonaws.com/142037127835/big-ingest-queue-prod
BIGBOI_APPSYNC_HTTP_DNS=5ub3o45ndbdcjfrxgb2qn3iqme.appsync-api.us-east-1.amazonaws.com
BIGBOI_APPSYNC_REALTIME_DNS=5ub3o45ndbdcjfrxgb2qn3iqme.appsync-realtime-api.us-east-1.amazonaws.com

# Secrets resolved in memory at runtime via 1Password (${OP_VAULT}/${OP_ITEM})
BIGBOI_SESSION_SECRET=op://${OP_VAULT}/${OP_ITEM}/session_secret
BIGBOI_APPSYNC_API_KEY=op-optional://${OP_VAULT}/${OP_ITEM}/appsync_api_key
BIGBOI_INGEST_DEVICE_TOKENS=op-optional://${OP_VAULT}/${OP_ITEM}/ingest_device_tokens
BIGBOI_INGEST_WEBHOOK_SECRET=op-optional://${OP_VAULT}/${OP_ITEM}/ingest_webhook_secret
AWS_ACCESS_KEY_ID=op-optional://${OP_VAULT}/${OP_ITEM}/aws_access_key_id
AWS_SECRET_ACCESS_KEY=op-optional://${OP_VAULT}/${OP_ITEM}/aws_secret_access_key
POCKET_ID_CLIENT_SECRET=op-optional://${OP_VAULT}/${OP_ITEM}/pocket_id_client_secret

# Pocket ID Passkey OIDC & Optional Giscus overrides
POCKET_ID_ISSUER=https://auth.fleet.datbdo.com
POCKET_ID_CLIENT_ID=big-boi-studio
POCKET_ID_REDIRECT_URI=https://bigboi.fleet.datbdo.com/auth/callback
BIGBOI_GISCUS_REPO=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_repo
BIGBOI_GISCUS_REPO_ID=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_repo_id
BIGBOI_GISCUS_CATEGORY=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_category
BIGBOI_GISCUS_CATEGORY_ID=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_category_id

# Fleet Core Integration
FLEET_API_URL=http://127.0.0.1:7443
FLEET_UI_URL=https://fleet.datbdo.com
EOF
    echo "==> Wrote 1Password-backed config to ${ENV_FILE} (mode 0600, ref op://${OP_VAULT}/${OP_ITEM})"
  else
    cat > "${ENV_FILE}" <<EOF
# Big Boi Lighthouse Daemon Configuration (generated by install.sh)
BIGBOI_HOST=127.0.0.1
BIGBOI_PORT=7810
BIGBOI_DATA_DIR=${DATA_DIR}
BIGBOI_OBSIDIAN_POSTS_DIR=${OBSIDIAN_POSTS}
BIGBOI_OBSIDIAN_DOCS_DIR=${OBSIDIAN_DOCS}
BIGBOI_STUDIO_DIST_DIR=${REPO_DIR}/packages/studio/dist
BIGBOI_WEB_PACKAGE_DIR=${REPO_DIR}/packages/web
AWS_REGION=us-east-1

# Public AWS Stack (BigBoiPublicStack-prod)
BIGBOI_SITE_BUCKET=big-public-site-prod
BIGBOI_DISTRIBUTION_ID=E27S979RGN208F
BIGBOI_BACKUP_BUCKET=${BACKUP_BUCKET}
BIGBOI_INGEST_QUEUE_URL=https://sqs.us-east-1.amazonaws.com/142037127835/big-ingest-queue-prod
BIGBOI_APPSYNC_HTTP_DNS=5ub3o45ndbdcjfrxgb2qn3iqme.appsync-api.us-east-1.amazonaws.com
BIGBOI_APPSYNC_REALTIME_DNS=5ub3o45ndbdcjfrxgb2qn3iqme.appsync-realtime-api.us-east-1.amazonaws.com

# Pocket ID Passkey OIDC
POCKET_ID_ISSUER=https://auth.fleet.datbdo.com
POCKET_ID_CLIENT_ID=big-boi-studio
POCKET_ID_REDIRECT_URI=https://bigboi.fleet.datbdo.com/auth/callback

# Fleet Core Integration
FLEET_API_URL=http://127.0.0.1:7443
FLEET_UI_URL=https://fleet.datbdo.com
EOF
    echo "==> Wrote default config to ${ENV_FILE} (mode 0600)"
  fi
  chmod 600 "${ENV_FILE}"
else
  echo "==> Keeping existing ${ENV_FILE} (pass --update-config to regenerate)"
fi

if [[ "${BOOTSTRAP}" == "true" || ! -f "${DATA_DIR}/bigboi.db" ]]; then
  if command -v aws >/dev/null 2>&1; then
    echo "==> Bootstrapping SQLite database and media from s3://${BACKUP_BUCKET}/bootstrap/..."
    "${SCRIPT_DIR}/bin/run-with-op.sh" aws s3 cp "s3://${BACKUP_BUCKET}/bootstrap/bigboi.db" "${DATA_DIR}/bigboi.db" --region us-east-1
    "${SCRIPT_DIR}/bin/run-with-op.sh" aws s3 sync "s3://${BACKUP_BUCKET}/bootstrap/media" "${DATA_DIR}/media" --region us-east-1
  else
    echo "  [warn] aws CLI not found; skipping S3 bootstrap."
  fi
fi

LITESTREAM_CFG="${CONFIG_DIR}/litestream.yml"
if [[ ! -f "${LITESTREAM_CFG}" ]]; then
  cp "${SCRIPT_DIR}/litestream.yml.template" "${LITESTREAM_CFG}"
  echo "==> Installed Litestream config to ${LITESTREAM_CFG}"
fi

cp "${SCRIPT_DIR}/manifest.json" "${PLUGIN_DST}/manifest.json"
cp -R "${SCRIPT_DIR}/skills/big-boi/"* "${SKILL_DST}/"

sed \
  -e "s|__NODE_BIN__|${NODE_BIN}|g" \
  -e "s|__REPO_DIR__|${REPO_DIR}|g" \
  -e "s|__HOME__|${HOME}|g" \
  -e "s|__OBSIDIAN_POSTS_DIR__|${OBSIDIAN_POSTS}|g" \
  -e "s|__OBSIDIAN_DOCS_DIR__|${OBSIDIAN_DOCS}|g" \
  "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi.plist.template" > "${PLIST_DST}"

echo "==> Installed Fleet plugin manifest -> ${PLUGIN_DST}/manifest.json"
echo "==> Installed Fleet skill -> ${SKILL_DST}/"
echo "==> Installed LaunchAgent -> ${PLIST_DST}"

LITESTREAM_BIN="$(command -v litestream || true)"
if [[ -n "${LITESTREAM_BIN}" && -f "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi-litestream.plist.template" ]]; then
  sed \
    -e "s|__LITESTREAM_BIN__|${LITESTREAM_BIN}|g" \
    -e "s|__REPO_DIR__|${REPO_DIR}|g" \
    -e "s|__HOME__|${HOME}|g" \
    "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi-litestream.plist.template" > "${LITESTREAM_PLIST_DST}"
  echo "==> Installed Litestream LaunchAgent -> ${LITESTREAM_PLIST_DST}"
fi

load_launchd_plist() {
  local plist_path="$1"
  local uid_num
  uid_num="$(id -u)"
  launchctl bootout "gui/${uid_num}" "${plist_path}" 2>/dev/null || true
  if launchctl bootstrap "gui/${uid_num}" "${plist_path}" 2>/dev/null; then
    echo "==> Loaded ${plist_path} via launchctl bootstrap"
  else
    launchctl load -w "${plist_path}"
    echo "==> Loaded ${plist_path} via launchctl load -w"
  fi
}

if [[ "${LOAD_LAUNCHD}" == "true" && "$(uname -s)" == "Darwin" ]]; then
  load_launchd_plist "${PLIST_DST}"
  if [[ -n "${LITESTREAM_BIN}" && -f "${LITESTREAM_PLIST_DST}" ]]; then
    load_launchd_plist "${LITESTREAM_PLIST_DST}"
  fi

  for attempt in 1 2 3 4 5; do
    if curl -fsS "http://127.0.0.1:7810/healthz" >/dev/null 2>&1; then
      echo "==> Health check passed: http://127.0.0.1:7810/healthz"
      break
    fi
    sleep 1
    if [[ "${attempt}" -eq 5 ]]; then
      echo "  [warn] Daemon not yet responding on 127.0.0.1:7810/healthz (check ~/Library/Logs/big-boi-daemon.err.log)"
    fi
  done
fi

if [[ -f "${REPO_DIR}/packages/daemon/dist/bin/cli.js" ]]; then
  echo "==> Running integration doctor..."
  "${NODE_BIN}" "${REPO_DIR}/packages/daemon/dist/bin/cli.js" doctor || true
fi
