# Big Boi v2 Cutover & Teardown Runbook

## 1. Deploy Staging Stack (Zero Impact on Live DNS)

```bash
./scripts/cutover.sh staging
```

Record the CDK outputs (`PublicSiteBucketName`, `DistributionId`, `DistributionDomainName`, `AppSyncEventsHttpDns`, `AppSyncEventsRealtimeDns`, `IngestQueueUrl`, `BackupBucketName`, `LighthousePublisherPolicyArn`).

## 2. Configure Off-VPN Mobile Share & Webhook Secrets in SSM

Default SSM values are `UNCONFIGURED` (fail-closed). Populate real random secrets before using `/api/ingest/share` or `/api/ingest/webhook`:

```bash
DEVICE_TOKEN="$(openssl rand -hex 32)"
WEBHOOK_SECRET="$(openssl rand -hex 32)"

aws ssm put-parameter --overwrite --type SecureString \
  --name "/big-boi/staging/ingest-device-tokens" \
  --value "${DEVICE_TOKEN}"

aws ssm put-parameter --overwrite --type SecureString \
  --name "/big-boi/staging/ingest-webhook-secret" \
  --value "${WEBHOOK_SECRET}"
```

(Repeat under `/big-boi/prod/...` before production cutover.)

## 3. Migrate Legacy Data & Initialize Private Realm

```bash
./scripts/export-amplify.sh /path/to/legacy-big-boi /tmp/bigboi-migration

node packages/daemon/dist/bin/cli.js migrate \
  --db "${HOME}/.local/share/big-boi/bigboi.db" \
  --media-out "${HOME}/.local/share/big-boi/media" \
  --resume /tmp/bigboi-migration/default-resume.json \
  --docs /tmp/bigboi-migration/docs \
  --changelog /tmp/bigboi-migration/CHANGELOG.md \
  --bundle-out "${HOME}/.local/share/big-boi/public-bundle"
```

If DynamoDB CSV exports exist (`posts.csv`, `public-references.csv`, `private-references.csv`, `public-event-messages.csv`), pass `--posts-csv`, `--public-refs-csv`, `--private-refs-csv`, `--public-events-csv`.

## 4. Install Pocket ID, Litestream & Fleet Plugin on Lighthouse

1. Configure Pocket ID behind `fleet edge` at `https://auth.fleet.datbdo.com` (see [fleet-plugin/pocket-id/README.md](../fleet-plugin/pocket-id/README.md)).
2. Build `packages/studio` and `packages/daemon`:
   ```bash
   pnpm --filter @big-boi/studio build
   pnpm --filter @big-boi/daemon build
   ```
3. Run `./fleet-plugin/install.sh`, load the LaunchAgent (`launchctl load -w ~/Library/LaunchAgents/io.github.bdatdo0601.big-boi.plist`), and start Litestream (`fleet-plugin/litestream.yml.template`).

## 5. Production Cutover (`datbdo.com`)

1. Build & sync the migrated public bundle to `big-public-site-prod`:
   ```bash
   ./scripts/cutover.sh prod-no-dns
   BIGBOI_BUNDLE_DIR="${HOME}/.local/share/big-boi/public-bundle" pnpm --filter @big-boi/web build
   aws s3 sync packages/web/dist s3://big-public-site-prod --delete
   ```
2. Verify on the staging/prod CloudFront `*.cloudfront.net` URL (`/`, `/resume`, `/blogs`, `/docs`, `/reference`, `/events`, `/share-target`, `/rss.xml`, `/pagefind/`).
3. Remove conflicting legacy Route 53 records ONLY for `datbdo.com`, `www.datbdo.com`, `reference.datbdo.com`, `docs.datbdo.com`, and `blogs.datbdo.com` (never touch `fleet.datbdo.com`, `inbox.fleet.datbdo.com`, `lighthouse.datbdo.com`, `wheels.datbdo.com`, `chiron.datbdo.com`, `me.datbdo.com`, `subscribe.datbdo.com`, `api.datbdo.com`).
4. Attach custom domains & ACM certificate via CDK:
   ```bash
   ./scripts/cutover.sh prod-attach
   ```

## 6. Retire Legacy v1 Stacks (After Cutover Verification)

1. Destroy old `BigCdkStack` (eliminating provisioned DynamoDB tables & Secrets Manager):
   ```bash
   # From legacy develop checkout big-cdk/
   npx cdk destroy --all
   ```
2. Tear down legacy Amplify backend (`amplify delete`) and archive Vercel `bigger-brain` project.
