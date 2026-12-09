#!/usr/bin/env bash
set -euo pipefail

# Exports legacy v1 data from a local checkout + optional AWS DynamoDB tables into a local staging folder.
# Usage: ./scripts/export-amplify.sh <legacy-repo-dir> <output-dir>

LEGACY_REPO="${1:?Usage: export-amplify.sh <legacy-repo-dir> <output-dir>}"
OUT_DIR="${2:?Usage: export-amplify.sh <legacy-repo-dir> <output-dir>}"

mkdir -p "${OUT_DIR}"

cp "${LEGACY_REPO}/src/assets/default-resume.json" "${OUT_DIR}/default-resume.json"
cp "${LEGACY_REPO}/CHANGELOG.md" "${OUT_DIR}/CHANGELOG.md"
rm -rf "${OUT_DIR}/docs"
cp -R "${LEGACY_REPO}/bigger-brain/content" "${OUT_DIR}/docs"

echo "Copied resume, docs, and CHANGELOG.md into ${OUT_DIR}."
echo "If you have CSV exports from DynamoDB (posts.csv, public-references.csv, private-references.csv, public-event-messages.csv), place them in ${OUT_DIR}/ before running migrate."
