#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
NODE_BIN="$(command -v node)"

PLUGIN_DST="${HOME}/.fleet/plugins/big-boi"
SKILL_DST="${HOME}/.local/share/fleet/skills/big-boi"
PLIST_DST="${HOME}/Library/LaunchAgents/io.github.bdatdo0601.big-boi.plist"

mkdir -p "${PLUGIN_DST}" "${SKILL_DST}" "${HOME}/Library/LaunchAgents" "${HOME}/.local/share/big-boi"

cp "${SCRIPT_DIR}/manifest.json" "${PLUGIN_DST}/manifest.json"
cp -R "${SCRIPT_DIR}/skills/big-boi/"* "${SKILL_DST}/"

OBSIDIAN_POSTS="${BIGBOI_OBSIDIAN_POSTS_DIR:-${HOME}/.local/share/big-boi/obsidian/posts}"
OBSIDIAN_DOCS="${BIGBOI_OBSIDIAN_DOCS_DIR:-${HOME}/.local/share/big-boi/obsidian/docs}"

sed \
  -e "s|__NODE_BIN__|${NODE_BIN}|g" \
  -e "s|__REPO_DIR__|${REPO_DIR}|g" \
  -e "s|__HOME__|${HOME}|g" \
  -e "s|__OBSIDIAN_POSTS_DIR__|${OBSIDIAN_POSTS}|g" \
  -e "s|__OBSIDIAN_DOCS_DIR__|${OBSIDIAN_DOCS}|g" \
  "${SCRIPT_DIR}/launchd/io.github.bdatdo0601.big-boi.plist.template" > "${PLIST_DST}"

echo "Installed Fleet plugin manifest to ${PLUGIN_DST}"
echo "Installed Fleet skill to ${SKILL_DST}"
echo "Rendered LaunchAgent plist to ${PLIST_DST}"
echo "Next: launchctl load -w ${PLIST_DST}"
