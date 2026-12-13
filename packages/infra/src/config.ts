import { z } from "zod";

export const InfraStageSchema = z.enum(["staging", "prod"]);

export const InfraStageWithDefaultSchema = InfraStageSchema.default("staging");

export type InfraStage = z.infer<typeof InfraStageSchema>;

export interface InfraConfig {
  readonly stage: InfraStage;
  readonly account?: string | undefined;
  readonly region: string;
  readonly rootDomain: string;
  readonly hostedZoneId: string;
  readonly bucketPrefix?: string | undefined;
  readonly siteSubdomains: readonly string[];
  readonly attachCustomDomains: boolean;
}

export interface ResolveInfraConfigOptions {
  readonly domain?: string | undefined;
  readonly hostedZoneId?: string | undefined;
  readonly account?: string | undefined;
  readonly region?: string | undefined;
  readonly bucketPrefix?: string | undefined;
  readonly siteSubdomains?: readonly string[] | undefined;
}

function readEnv(key: string): string {
  return (process.env[key] ?? "").trim();
}

function resolveOptionalString(value: string | undefined, envKey: string): string {
  const candidate = value?.trim() ?? "";

  if (candidate.length > 0) {
    return candidate;
  }

  return readEnv(envKey);
}

export function resolveInfraConfig(
  stage: InfraStage,
  attachCustomDomains: boolean,
  options?: ResolveInfraConfigOptions,
): InfraConfig {
  if (stage === "staging" && attachCustomDomains) {
    throw new Error("attachCustomDomains=true is only allowed when stage=prod");
  }

  const rootDomain = resolveOptionalString(options?.domain, "BIGBOI_CDK_DOMAIN").toLowerCase();
  const hostedZoneId = resolveOptionalString(options?.hostedZoneId, "BIGBOI_CDK_HOSTED_ZONE_ID");

  const rawAccount =
    resolveOptionalString(options?.account, "BIGBOI_CDK_ACCOUNT") || readEnv("CDK_DEFAULT_ACCOUNT");

  const region = resolveOptionalString(options?.region, "BIGBOI_CDK_REGION") || "us-east-1";

  const rawBucketPrefix = resolveOptionalString(
    options?.bucketPrefix,
    "BIGBOI_CDK_BUCKET_PREFIX",
  ).toLowerCase();

  if (rootDomain.length > 0 && !/^[a-z0-9.-]+$/.test(rootDomain)) {
    throw new Error(`Invalid CDK domain "${rootDomain}": must contain only [a-z0-9.-]`);
  }

  if (rawBucketPrefix.length > 0 && !/^[a-z0-9-]+$/.test(rawBucketPrefix)) {
    throw new Error(
      `Invalid CDK bucketPrefix "${rawBucketPrefix}": must contain only lowercase [a-z0-9-]`,
    );
  }

  if (attachCustomDomains && (rootDomain.length === 0 || hostedZoneId.length === 0)) {
    throw new Error(
      "attachCustomDomains=true requires domain and hostedZoneId (pass -c domain=<domain> -c hostedZoneId=<zone-id> or set BIGBOI_CDK_DOMAIN / BIGBOI_CDK_HOSTED_ZONE_ID)",
    );
  }

  return {
    stage,
    account: rawAccount.length > 0 ? rawAccount : undefined,
    region,
    rootDomain,
    hostedZoneId,
    bucketPrefix: rawBucketPrefix.length > 0 ? rawBucketPrefix : undefined,
    siteSubdomains: options?.siteSubdomains ?? ["www", "reference", "docs", "blogs"],
    attachCustomDomains,
  };
}
