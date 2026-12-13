# Self-Hosting Big Boi as a Fleet Plugin

Install Big Boi on any Fleet Lighthouse to run your own private Studio behind Pocket ID, connect personal integrations, and optionally publish a zero-DB static site on AWS.

## 1. Prerequisites

- A working **Fleet** installation with a mesh/edge domain (`<your-fleet-domain>`, for example `fleet.example.com`).
- **Pocket ID** exposed on your Fleet edge at `https://auth.<your-fleet-domain>`.
- **Optional (for publishing a public website):** An AWS account with Route 53 hosted zone for your public domain (for example `example.com`) and the AWS CDK bootstrap stack (`cdk bootstrap`).

## 2. Install the Plugin

Run the Fleet plugin installer on your Lighthouse host:

```bash
fleet plugin install --setup github:bdatdo0601/big-boi
```

Fleet downloads the prebuilt release bundle matching your host OS and CPU architecture (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, or `linux/amd64`), expands `${FLEET_DOMAIN}` and `${PLUGIN_URL}` in the service environment, starts the plugin daemon on `127.0.0.1:7810`, and exposes Studio over the mesh at `https://bigboi.<your-fleet-domain>`.

## 3. Configure Pocket ID OIDC

1. Open Pocket ID and create a new OIDC Client (for example **Big Boi Studio**).
2. Enable **PKCE** (Public Client) or copy the Client Secret if disabled.
3. Add the callback URL shown in Studio → **Site & Domain** (or `https://bigboi.<your-fleet-domain>/auth/callback`).
4. Set the Client ID (and optional secret) on the plugin:

```bash
fleet plugin secret set big-boi pocket_id_client_id=<CLIENT_ID>
# Optional if PKCE public client is disabled:
fleet plugin secret set big-boi pocket_id_client_secret=<CLIENT_SECRET>
```

5. Restart or reload the plugin:

```bash
fleet plugin restart big-boi
```

## 4. First-Run Site & Domain Setup in Studio

1. Open `https://bigboi.<your-fleet-domain>` and sign in with your Passkey via Pocket ID.
2. Navigate to **Site & Domain** (`/site`) in the left sidebar.
3. Fill in your site identity and routing settings:
   - **Owner Name**: Your name (shown in header monogram fallback, footer, RSS, and legal pages).
   - **Site Title**: Your site brand title (for example `example.com` or `Alex Rivera`).
   - **Site Description**: Meta and RSS feed description.
   - **Public Site Origin**: Your public HTTPS origin (for example `https://example.com`).
   - **Enable Subdomain Routing**: Check if routing `blogs.<domain>`, `docs.<domain>`, and `reference.<domain>` through CloudFront.
   - **Changelog GitHub Repo**: Optional `owner/repo` string shown on `/changelogs`.
   - **Studio URL / Fleet UI URL / Extra CORS Origins**: Auto-detected from `FLEET_DOMAIN`, or override manually.
4. Click **Save Site Settings**. The backend persists your settings in Fleet config and updates `/api/ping` CORS headers immediately.
5. Copy any OAuth callback URLs (Google, GitHub, X) from the **Detected Mesh & OAuth URLs** panel on the right when configuring optional integrations in **Integrations** (`/integrations`).

## 5. Optional: Deploy Your Public Site on AWS (Zero-DB)

The `packages/infra` workspace deploys S3 buckets, CloudFront with the subdomain router Function, ACM DNS-validated certificates, Route 53 aliases, and AppSync Events.

### Manual CDK Deploy

```bash
pnpm install --frozen-lockfile
pnpm --filter @big-boi/infra build

pnpm --filter @big-boi/infra exec cdk deploy BigBoiPublicStack-prod \
  -c stage=prod \
  -c attachCustomDomains=true \
  -c domain=example.com \
  -c hostedZoneId=ZEXAMPLE123456 \
  -c account=111111111111
```

Context parameters can also be passed via environment variables:

- `BIGBOI_CDK_DOMAIN` — Root public domain (`example.com`).
- `BIGBOI_CDK_HOSTED_ZONE_ID` — Route 53 Hosted Zone ID.
- `BIGBOI_CDK_ACCOUNT` — Target AWS account ID.
- `BIGBOI_CDK_REGION` — AWS region (defaults to `us-east-1`).
- `BIGBOI_CDK_BUCKET_PREFIX` — Optional prefix to produce deterministic S3 bucket names (`<prefix>-public-site-<stage>`, `<prefix>-media-<stage>`, `<prefix>-private-backup-<stage>`). Omit to let CloudFormation generate globally unique bucket names.

### Wire Publisher Credentials into Fleet

After `cdk deploy` completes, connect its outputs (`PublicSiteBucketName`, `DistributionId`, `BackupBucketName`, `MediaBucketName`, `AppSyncEventsHttpDns`, `AppSyncEventsRealtimeDns`, `AppSyncEventsApiKey`, `LighthousePublisherPolicyArn`) via `./fleet-plugin/onboard.sh --stage prod` or set them with `fleet plugin secret set big-boi ...`.

### GitHub Actions Automation (Forks)

CI runs deploy and release workflows without hardcoded account IDs or domains:

- `deploy-infra` runs on pushes to `develop` only when the GitHub repository variable `vars.BIGBOI_CDK_DOMAIN` is non-empty.
- Set these repository variables and secrets on your fork if you want CI to deploy your AWS stack automatically:
  - Variables: `BIGBOI_CDK_DOMAIN`, `BIGBOI_CDK_HOSTED_ZONE_ID`, `BIGBOI_CDK_ACCOUNT`, optional `BIGBOI_CDK_BUCKET_PREFIX`, and optional `BIGBOI_STUDIO_URL` (for `publish-escape-hatch.yml`).
  - Secret: `AWS_DEPLOY_ROLE_ARN` (provisioned via `./scripts/setup-github-oidc.sh`).
