#!/usr/bin/env bash
set -euo pipefail

# Smooth one-command onboarding installer for Big Boi on Fleet Lighthouse.
# Usage:
#   ./fleet-plugin/install.sh [--bootstrap] [--with-1password] [--op-vault FleetAgent] [--op-item plugin-big-boi] [--backup-bucket big-private-backup-prod] [--update-config] [--no-load]

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
BACKUP_BUCKET="${BIGBOI_BACKUP_BUCKET:-big-private-backup-prod}"
BOOTSTRAP=false
LOAD_LAUNCHD=true
UPDATE_CONFIG=false
OP_MODE="auto"
OP_VAULT="${BIGBOI_OP_VAULT:-FleetAgent}"
OP_ITEM="${BIGBOI_OP_ITEM:-plugin-big-boi}"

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
  --op-vault <name>        1Password vault name (default: FleetAgent)
  --op-item <title>        1Password item title (default: plugin-big-boi)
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
for optional_cmd in go make aws pnpm node typst litestream op signal-cli; do
  if ! command -v "${optional_cmd}" >/dev/null 2>&1; then
    case "${optional_cmd}" in
      typst|litestream|signal-cli)
        echo "  [warn] '${optional_cmd}' not found (install with: brew install ${optional_cmd})"
        ;;
      op)
        echo "  [warn] 'op' (1Password CLI) not found (install with: brew install 1password-cli)"
        ;;
      *)
        echo "  [info] '${optional_cmd}' not found in PATH"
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

BIGBOI_BIN=""
if [[ -x "${SCRIPT_DIR}/runtime/big-boi" ]]; then
  BIGBOI_BIN="${SCRIPT_DIR}/runtime/big-boi"
elif [[ -x "${REPO_DIR}/bin/big-boi" ]]; then
  BIGBOI_BIN="${REPO_DIR}/bin/big-boi"
elif [[ -f "${REPO_DIR}/go.mod" ]] && command -v make >/dev/null 2>&1 && command -v go >/dev/null 2>&1; then
  echo "==> Building Go binary (./bin/big-boi)..."
  (cd "${REPO_DIR}" && make build)
  BIGBOI_BIN="${REPO_DIR}/bin/big-boi"
fi

if [[ -z "${BIGBOI_BIN}" || ! -x "${BIGBOI_BIN}" ]]; then
  echo "Error: big-boi Go binary not found at ${SCRIPT_DIR}/runtime/big-boi or ${REPO_DIR}/bin/big-boi (run 'make build' first)." >&2
  exit 1
fi
echo "  [ok] big-boi binary: ${BIGBOI_BIN}"

ENV_FILE="${CONFIG_DIR}/config.env"
if [[ ! -f "${ENV_FILE}" || "${UPDATE_CONFIG}" == "true" ]]; then
  if [[ "${OP_MODE}" == "on" ]]; then
    (
      umask 077
      cat > "${ENV_FILE}" <<EOF
# Big Boi Lighthouse Daemon Configuration (1Password mode; zero plaintext secrets on disk)
BIGBOI_HOST=127.0.0.1
BIGBOI_PORT=7810
BIGBOI_DATA_DIR=${DATA_DIR}
BIGBOI_OBSIDIAN_POSTS_DIR=${OBSIDIAN_POSTS}
BIGBOI_OBSIDIAN_DOCS_DIR=${OBSIDIAN_DOCS}
AWS_REGION=us-east-1

# Public AWS Stack (BigBoiPublicStack-prod)
BIGBOI_SITE_BUCKET=op-optional://${OP_VAULT}/${OP_ITEM}/site_bucket
BIGBOI_DISTRIBUTION_ID=op-optional://${OP_VAULT}/${OP_ITEM}/distribution_id
BIGBOI_BACKUP_BUCKET=op-optional://${OP_VAULT}/${OP_ITEM}/backup_bucket
BIGBOI_MEDIA_BUCKET=op-optional://${OP_VAULT}/${OP_ITEM}/media_bucket
BIGBOI_APPSYNC_HTTP_DNS=op-optional://${OP_VAULT}/${OP_ITEM}/appsync_http_dns
BIGBOI_APPSYNC_REALTIME_DNS=op-optional://${OP_VAULT}/${OP_ITEM}/appsync_realtime_dns
BIGBOI_INTEREST_FEED_TOKENS_PARAM=/big-boi/prod/interest-feed-tokens

# Secrets resolved in memory at runtime via 1Password (${OP_VAULT}/${OP_ITEM})
BIGBOI_SESSION_SECRET=op://${OP_VAULT}/${OP_ITEM}/session_secret
BIGBOI_APPSYNC_API_KEY=op-optional://${OP_VAULT}/${OP_ITEM}/appsync_api_key
BIGBOI_INTEREST_FEED_TOKENS=op-optional://${OP_VAULT}/${OP_ITEM}/interest_feed_tokens
BIGBOI_OPENROUTER_API_KEY=op-optional://${OP_VAULT}/${OP_ITEM}/openrouter_api_key
AWS_ACCESS_KEY_ID=op-optional://${OP_VAULT}/${OP_ITEM}/aws_access_key_id
AWS_SECRET_ACCESS_KEY=op-optional://${OP_VAULT}/${OP_ITEM}/aws_secret_access_key
POCKET_ID_CLIENT_ID=op-optional://${OP_VAULT}/${OP_ITEM}/pocket_id_client_id
POCKET_ID_CLIENT_SECRET=op-optional://${OP_VAULT}/${OP_ITEM}/pocket_id_client_secret

FLEET_DOMAIN_VALUE="${FLEET_DOMAIN:-fleet.example.com}"
# Pocket ID Passkey OIDC & Optional Giscus overrides
POCKET_ID_ISSUER="${POCKET_ID_ISSUER:-https://auth.${FLEET_DOMAIN_VALUE}}"
POCKET_ID_REDIRECT_URI="${POCKET_ID_REDIRECT_URI:-https://bigboi.${FLEET_DOMAIN_VALUE}/auth/callback}"
BIGBOI_X_REDIRECT_URI="${BIGBOI_X_REDIRECT_URI:-https://bigboi.${FLEET_DOMAIN_VALUE}/api/events/x/oauth/callback}"
BIGBOI_GISCUS_REPO=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_repo
BIGBOI_GISCUS_REPO_ID=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_repo_id
BIGBOI_GISCUS_CATEGORY=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_category
BIGBOI_GISCUS_CATEGORY_ID=op-optional://${OP_VAULT}/${OP_ITEM}/giscus_category_id

# Fleet Core Integration
FLEET_API_URL=http://127.0.0.1:7443
FLEET_UI_URL="${FLEET_UI_URL:-https://${FLEET_DOMAIN_VALUE}}"
EOF
    )
    echo "==> Wrote 1Password-backed config to ${ENV_FILE} (mode 0600, ref op://${OP_VAULT}/${OP_ITEM})"
  else
    (
      umask 077
      cat > "${ENV_FILE}" <<EOF
# Big Boi Lighthouse Daemon Configuration (generated by install.sh)
BIGBOI_HOST=127.0.0.1
BIGBOI_PORT=7810
BIGBOI_DATA_DIR=${DATA_DIR}
BIGBOI_OBSIDIAN_POSTS_DIR=${OBSIDIAN_POSTS}
BIGBOI_OBSIDIAN_DOCS_DIR=${OBSIDIAN_DOCS}
AWS_REGION=us-east-1

# Public AWS Stack (BigBoiPublicStack-prod)
BIGBOI_SITE_BUCKET=big-public-site-prod
BIGBOI_MEDIA_BUCKET=big-media-prod
BIGBOI_BACKUP_BUCKET=${BACKUP_BUCKET}
BIGBOI_INTEREST_FEED_TOKENS_PARAM=/big-boi/prod/interest-feed-tokens

# Pocket ID Passkey OIDC
POCKET_ID_ISSUER=${POCKET_ID_ISSUER:-https://auth.${FLEET_DOMAIN:-fleet.example.com}}
POCKET_ID_CLIENT_ID=${POCKET_ID_CLIENT_ID:-big-boi-studio}
POCKET_ID_REDIRECT_URI=${POCKET_ID_REDIRECT_URI:-https://bigboi.${FLEET_DOMAIN:-fleet.example.com}/auth/callback}
BIGBOI_X_REDIRECT_URI=${BIGBOI_X_REDIRECT_URI:-https://bigboi.${FLEET_DOMAIN:-fleet.example.com}/api/events/x/oauth/callback}

# Fleet Core Integration
FLEET_API_URL=http://127.0.0.1:7443
FLEET_UI_URL=${FLEET_UI_URL:-https://${FLEET_DOMAIN:-fleet.example.com}}
EOF
    )
    echo "==> Wrote default config to ${ENV_FILE} (mode 0600)"
  fi
  chmod 600 "${ENV_FILE}"
else
  echo "==> Keeping existing ${ENV_FILE} (pass --update-config to regenerate)"
fi

if [[ "${BOOTSTRAP}" == "true" ]]; then
  if command -v aws >/dev/null 2>&1; then
    echo "==> Bootstrapping SQLite database and media from s3://${BACKUP_BUCKET}/bootstrap/..."
    if "${SCRIPT_DIR}/bin/run-with-op.sh" aws s3 cp "s3://${BACKUP_BUCKET}/bootstrap/bigboi.db" "${DATA_DIR}/bigboi.db" --region us-east-1; then
      echo "  [info] Downloaded ${DATA_DIR}/bigboi.db; run '${BIGBOI_BIN} migrate --from ${DATA_DIR}/bigboi.db' to import into Fleet Plugin Store."
    fi
    "${SCRIPT_DIR}/bin/run-with-op.sh" aws s3 sync "s3://${BACKUP_BUCKET}/bootstrap/media" "${DATA_DIR}/media" --region us-east-1 || true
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

escape_sed_repl() {
  printf '%s' "$1" | sed -e 's/[\\&|]/\\&/g'
}

ESC_BIGBOI_BIN="$(escape_sed_repl "${BIGBOI_BIN}")"
ESC_SCRIPT_DIR="$(escape_sed_repl "${SCRIPT_DIR}")"
ESC_REPO_DIR="$(escape_sed_repl "${REPO_DIR}")"
ESC_HOME="$(escape_sed_repl "${HOME}")"
ESC_OBSIDIAN_POSTS="$(escape_sed_repl "${OBSIDIAN_POSTS}")"
ESC_OBSIDIAN_DOCS="$(escape_sed_repl "${OBSIDIAN_DOCS}")"

sed \
  -e "s|__BIGBOI_BIN__|${ESC_BIGBOI_BIN}|g" \
  -e "s|__SCRIPT_DIR__|${ESC_SCRIPT_DIR}|g" \
  -e "s|__REPO_DIR__|${ESC_REPO_DIR}|g" \
  -e "s|__HOME__|${ESC_HOME}|g" \
  -e "s|__OBSIDIAN_POSTS_DIR__|${ESC_OBSIDIAN_POSTS}|g" \
  -e "s|__OBSIDIAN_DOCS_DIR__|${ESC_OBSIDIAN_DOCS}|g" \
  "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi.plist.template" > "${PLIST_DST}"

echo "==> Installed Fleet plugin manifest -> ${PLUGIN_DST}/manifest.json"
echo "==> Installed Fleet skill -> ${SKILL_DST}/"
echo "==> Installed LaunchAgent -> ${PLIST_DST}"

LITESTREAM_BIN="$(command -v litestream || true)"
if [[ -n "${LITESTREAM_BIN}" && -f "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi-litestream.plist.template" ]]; then
  ESC_LITESTREAM_BIN="$(escape_sed_repl "${LITESTREAM_BIN}")"
  sed \
    -e "s|__LITESTREAM_BIN__|${ESC_LITESTREAM_BIN}|g" \
    -e "s|__REPO_DIR__|${ESC_REPO_DIR}|g" \
    -e "s|__HOME__|${ESC_HOME}|g" \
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

if [[ -x "${BIGBOI_BIN}" ]]; then
  echo "==> Running integration doctor..."
  "${SCRIPT_DIR}/bin/run-with-op.sh" "${BIGBOI_BIN}" doctor || true
fi
