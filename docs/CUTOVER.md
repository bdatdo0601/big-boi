# Big Boi v2 Cutover & Teardown Runbook

## 1. Deploy Staging Stack (Zero Impact on Live DNS)

```bash
./scripts/cutover.sh staging
```

Record the CDK outputs (`PublicSiteBucketName`, `MediaBucketName`, `DistributionId`, `DistributionDomainName`, `AppSyncEventsHttpDns`, `AppSyncEventsRealtimeDns`, `IngestFunctionUrl`, `BackupBucketName`, `InterestFeedTokensParamName`, `LighthousePublisherPolicyArn`).

## 2. Configure Private Interest Feed Token in SSM

Default SSM values are `UNCONFIGURED` (fail-closed). Populate a real random token before serving `/api/interest/rss.xml` or `/api/interest/feed.json`:

```bash
INTEREST_TOKEN="$(openssl rand -hex 32)"

aws ssm put-parameter --overwrite --type SecureString \
  --name "/big-boi/staging/interest-feed-tokens" \
  --value "${INTEREST_TOKEN}"
```

(Repeat under `/big-boi/prod/interest-feed-tokens` before production cutover.)

## 3. Migrate Legacy Data & Initialize Private Realm

```bash
./scripts/export-amplify.sh /path/to/legacy-big-boi /tmp/bigboi-migration

make generate
make build

./bin/big-boi migrate --from /path/to/legacy-bigboi.db
```

Pass `--local` to `migrate` when targeting a standalone `~/.local/share/big-boi/local-store.db` instead of Fleet Plugin Store (`~/.fleet/plugin-data/big-boi/store.db`).

## 4. Install Fleet Plugin on Lighthouse

1. Enable Fleet Core Edge SSO at `https://<your-fleet-domain>/_fleet/auth/callback` (see [fleet-plugin/pocket-id/README.md](../fleet-plugin/pocket-id/README.md)).
2. Install the plugin and wire AWS + 1Password secrets via Fleet:
   ```bash
   fleet plugin install --setup github:bdatdo0601/big-boi
   fleet plugin setup --setup-aws big-boi
   ```
3. Verify prerequisites and connectivity:
   ```bash
   fleet plugin doctor big-boi
   ```

## 5. Production Cutover (`<your-domain>`)

1. Deploy the production stack without custom domains first, then build and sync the static site:
   ```bash
   ./scripts/cutover.sh prod-no-dns
   ./bin/big-boi build --local=false --out /tmp/public-dist
   ```
   Running `./bin/big-boi serve` with AWS credentials enabled automatically performs incremental S3 diff sync + CloudFront invalidation.
2. Verify on the CloudFront `*.cloudfront.net` URL (`/`, `/resume`, `/resume.pdf`, `/blogs`, `/docs`, `/changelogs`, `/reference`, `/events`, `/hall-of-media`, `/interest`, `/rss.xml`).
3. Remove conflicting legacy Route 53 records ONLY for `<your-domain>`, `www.<your-domain>`, `reference.<your-domain>`, `docs.<your-domain>`, and `blogs.<your-domain>` (never touch `fleet.*` or unrelated subdomains).
4. Attach custom domains & ACM certificate via CDK:
   ```bash
   BIGBOI_CDK_DOMAIN=<your-domain> BIGBOI_CDK_HOSTED_ZONE_ID=<zone-id> ./scripts/cutover.sh prod-attach
   ```

## 6. Retire Legacy v1 Stacks (After Cutover Verification)

1. Destroy old `BigCdkStack` (eliminating provisioned DynamoDB tables & Secrets Manager):
   ```bash
   # From legacy develop checkout big-cdk/
   npx cdk destroy --all
   ```
2. Tear down legacy Amplify backend (`amplify delete`) and archive Vercel `bigger-brain` project.
