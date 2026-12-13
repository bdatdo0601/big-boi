#!/usr/bin/env bash
set -euo pipefail

# Interactive/explicit cutover helper for deploying BigBoiPublicStack.
# Usage:
#   ./scripts/cutover.sh staging
#   BIGBOI_CDK_DOMAIN=example.com BIGBOI_CDK_HOSTED_ZONE_ID=Z1234567890 ./scripts/cutover.sh prod-attach

MODE="${1:-staging}"

case "${MODE}" in
  staging)
    echo "Deploying BigBoiPublicStack-staging (no custom domains attached)..."
    pnpm --filter @big-boi/infra exec cdk deploy BigBoiPublicStack-staging
    ;;
  prod-no-dns)
    echo "Deploying BigBoiPublicStack-prod (CloudFront default domain only)..."
    pnpm --filter @big-boi/infra exec cdk deploy BigBoiPublicStack-prod -c stage=prod
    ;;
  prod-attach)
    if [[ -z "${BIGBOI_CDK_DOMAIN:-}" || -z "${BIGBOI_CDK_HOSTED_ZONE_ID:-}" ]]; then
      echo "Set BIGBOI_CDK_DOMAIN and BIGBOI_CDK_HOSTED_ZONE_ID before running prod-attach" >&2
      exit 1
    fi
    echo "Deploying BigBoiPublicStack-prod WITH Route 53 aliases for ${BIGBOI_CDK_DOMAIN} (apex, www, reference, docs, blogs)..."
    pnpm --filter @big-boi/infra exec cdk deploy BigBoiPublicStack-prod -c stage=prod -c attachCustomDomains=true
    ;;
  *)
    echo "Unknown mode: ${MODE}. Use staging | prod-no-dns | prod-attach" >&2
    exit 1
    ;;
esac
