import { z } from "zod";

export const InfraStageSchema = z.enum(["staging", "prod"]);

export const InfraStageWithDefaultSchema = InfraStageSchema.default("staging");

export type InfraStage = z.infer<typeof InfraStageSchema>;

export interface InfraConfig {
  readonly stage: InfraStage;
  readonly account: string;
  readonly region: string;
  readonly rootDomain: string;
  readonly hostedZoneId: string;
  readonly siteSubdomains: readonly string[];
  readonly attachCustomDomains: boolean;
}

export function resolveInfraConfig(stage: InfraStage, attachCustomDomains: boolean): InfraConfig {
  if (stage === "staging" && attachCustomDomains) {
    throw new Error("attachCustomDomains=true is only allowed when stage=prod");
  }

  return {
    stage,
    account: "142037127835",
    region: "us-east-1",
    rootDomain: "datbdo.com",
    hostedZoneId: "Z0740047R4VY34Y3PM06",
    siteSubdomains: ["www", "reference", "docs", "blogs"],
    attachCustomDomains,
  };
}
