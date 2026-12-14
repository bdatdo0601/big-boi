#!/usr/bin/env bash
set -euo pipefail

# Provisions AWS IAM GitHub Actions OIDC provider + BigBoiGitHubActionsRole
# and sets the required GitHub Actions secrets on the target GitHub repository.

REPO="${GITHUB_REPOSITORY:-}"
if [[ -z "${REPO}" ]] && command -v gh >/dev/null 2>&1; then
  REPO="$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null || true)"
fi
if [[ -z "${REPO}" ]] && command -v git >/dev/null 2>&1; then
  ORIGIN_URL="$(git remote get-url origin 2>/dev/null || true)"
  if [[ "${ORIGIN_URL}" =~ github\.com[:/]([^/]+/[^/.]+)(\.git)?$ ]]; then
    REPO="${BASH_REMATCH[1]}"
  fi
fi
if [[ -z "${REPO}" ]]; then
  echo "Error: could not detect GitHub repository. Set GITHUB_REPOSITORY=owner/repo and re-run." >&2
  exit 1
fi
REGION="${AWS_REGION:-us-east-1}"
ROLE_NAME="BigBoiGitHubActionsRole"
STACK_NAME="BigBoiPublicStack-prod"
DISTRIBUTION_ID="${CLOUDFRONT_DISTRIBUTION_ID:-}"

if [[ -z "${DISTRIBUTION_ID}" ]]; then
  DISTRIBUTION_ID="$(aws cloudformation describe-stacks \
    --stack-name "${STACK_NAME}" \
    --region "${REGION}" \
    --query "Stacks[0].Outputs[?OutputKey=='DistributionId'].OutputValue | [0]" \
    --output text 2>/dev/null || true)"
fi

if [[ -z "${DISTRIBUTION_ID}" || "${DISTRIBUTION_ID}" == "None" ]]; then
  echo "Set CLOUDFRONT_DISTRIBUTION_ID or deploy ${STACK_NAME} first" >&2
  exit 1
fi

ACCOUNT_ID="$(aws sts get-caller-identity --query Account --output text --region "${REGION}")"
OIDC_ARN="arn:aws:iam::${ACCOUNT_ID}:oidc-provider/token.actions.githubusercontent.com"

echo "==> Ensuring GitHub Actions OIDC provider exists in account ${ACCOUNT_ID}..."
if ! aws iam get-open-id-connect-provider --open-id-connect-provider-arn "${OIDC_ARN}" >/dev/null 2>&1; then
  aws iam create-open-id-connect-provider \
    --url "https://token.actions.githubusercontent.com" \
    --client-id-list "sts.amazonaws.com" \
    --thumbprint-list "6938fd4d98bab03faadb97b34396831e3780aea1" "1c58a3a8518e8759bf075b76b750d4f2df264fcd" >/dev/null
  echo "  [ok] Created OIDC provider ${OIDC_ARN}"
else
  echo "  [ok] OIDC provider already exists: ${OIDC_ARN}"
fi

TRUST_POLICY="$(cat <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {
        "Federated": "${OIDC_ARN}"
      },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": {
          "token.actions.githubusercontent.com:aud": "sts.amazonaws.com"
        },
        "StringLike": {
          "token.actions.githubusercontent.com:sub": [
            "repo:${REPO}:ref:refs/heads/develop",
            "repo:${REPO}:ref:refs/heads/main",
            "repo:${REPO}:environment:prod"
          ]
        }
      }
    }
  ]
}
EOF
)"

echo "==> Creating/updating IAM role ${ROLE_NAME}..."
if ! aws iam get-role --role-name "${ROLE_NAME}" >/dev/null 2>&1; then
  aws iam create-role \
    --role-name "${ROLE_NAME}" \
    --assume-role-policy-document "${TRUST_POLICY}" \
    --description "Least-privilege GitHub Actions OIDC role for Big Boi CDK deploy and site publish" >/dev/null
else
  aws iam update-assume-role-policy \
    --role-name "${ROLE_NAME}" \
    --policy-document "${TRUST_POLICY}"
fi

CDK_DEPLOY_POLICY="$(cat <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "AssumeCdkBootstrapRoles",
      "Effect": "Allow",
      "Action": "sts:AssumeRole",
      "Resource": "arn:aws:iam::${ACCOUNT_ID}:role/cdk-hnb659fds-*-${ACCOUNT_ID}-${REGION}"
    },
    {
      "Sid": "ReadStackAndBootstrapVersion",
      "Effect": "Allow",
      "Action": [
        "cloudformation:DescribeStacks",
        "ssm:GetParameter"
      ],
      "Resource": [
        "arn:aws:cloudformation:${REGION}:${ACCOUNT_ID}:stack/${STACK_NAME}/*",
        "arn:aws:ssm:${REGION}:${ACCOUNT_ID}:parameter/cdk-bootstrap/hnb659fds/version"
      ]
    }
  ]
}
EOF
)"

aws iam put-role-policy \
  --role-name "${ROLE_NAME}" \
  --policy-name "BigBoiCdkDeployPolicy" \
  --policy-document "${CDK_DEPLOY_POLICY}"

PUBLISHER_POLICY_ARN="arn:aws:iam::${ACCOUNT_ID}:policy/BigBoiLighthousePublisherPolicy-prod"
aws iam attach-role-policy --role-name "${ROLE_NAME}" --policy-arn "${PUBLISHER_POLICY_ARN}"

ROLE_ARN="arn:aws:iam::${ACCOUNT_ID}:role/${ROLE_NAME}"
echo "  [ok] Configured IAM role: ${ROLE_ARN}"

echo "==> Setting GitHub Actions secrets on ${REPO}..."
gh secret set AWS_DEPLOY_ROLE_ARN -R "${REPO}" --body "${ROLE_ARN}"
gh secret set AWS_PUBLISHER_ROLE_ARN -R "${REPO}" --body "${ROLE_ARN}"
gh secret set CLOUDFRONT_DISTRIBUTION_ID -R "${REPO}" --body "${DISTRIBUTION_ID}"
echo "  [ok] GitHub Actions secrets configured."
