#!/usr/bin/env bash
set -euo pipefail

# Resolves ~/.config/big-boi/config.env (including op:// and op-optional:// refs)
# into process environment in memory and execs the target command (e.g. litestream, aws).

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <command> [args...]" >&2
  exit 1
fi

CONFIG_FILE="${BIGBOI_CONFIG_FILE:-${HOME}/.config/big-boi/config.env}"
TOKEN_FILE="${BIGBOI_OP_TOKEN_FILE:-${HOME}/.fleet/op-service-account.token}"

if [[ -z "${OP_SERVICE_ACCOUNT_TOKEN:-}" && -f "${TOKEN_FILE}" ]]; then
  OP_SERVICE_ACCOUNT_TOKEN="$(tr -d '\r\n' < "${TOKEN_FILE}")"
  export -- OP_SERVICE_ACCOUNT_TOKEN
fi

strip_quotes() {
  local val="$1"
  if [[ ${#val} -ge 2 ]]; then
    if [[ "${val:0:1}" == '"' && "${val: -1}" == '"' ]]; then
      printf '%s' "${val:1:${#val}-2}"
      return
    fi
    if [[ "${val:0:1}" == "'" && "${val: -1}" == "'" ]]; then
      printf '%s' "${val:1:${#val}-2}"
      return
    fi
  fi
  printf '%s' "${val}"
}

if [[ -f "${CONFIG_FILE}" ]]; then
  while IFS= read -r raw_line || [[ -n "${raw_line}" ]]; do
    line="${raw_line#"${raw_line%%[![:space:]]*}"}"
    line="${line%"${line##*[![:space:]]}"}"
    [[ -z "${line}" || "${line}" == \#* ]] && continue
    [[ "${line}" == export\ * ]] && line="${line#export }"
    [[ "${line}" != *=* ]] && continue

    key="${line%%=*}"
    key="${key%"${key##*[![:space:]]}"}"
    if [[ ! "${key}" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
      echo "Error: invalid environment key '${key}' in ${CONFIG_FILE}" >&2
      exit 1
    fi
    raw_val="${line#*=}"
    raw_val="${raw_val#"${raw_val%%[![:space:]]*}"}"
    val="$(strip_quotes "${raw_val}")"

    if [[ "${val}" == op://* ]]; then
      if ! command -v op >/dev/null 2>&1; then
        echo "Error: 'op' CLI is required to resolve ${key} (${val})" >&2
        exit 1
      fi
      resolved="$(op read --no-newline "${val}")"
      export -- "${key}=${resolved}"
    elif [[ "${val}" == op-optional://* ]]; then
      if command -v op >/dev/null 2>&1; then
        op_ref="op://${val#op-optional://}"
        if resolved="$(op read --no-newline "${op_ref}" 2>/dev/null)" && [[ -n "${resolved}" ]]; then
          export -- "${key}=${resolved}"
        fi
      fi
    elif [[ -n "${val}" ]]; then
      export -- "${key}=${val}"
    fi
  done < "${CONFIG_FILE}"
fi

exec "$@"
