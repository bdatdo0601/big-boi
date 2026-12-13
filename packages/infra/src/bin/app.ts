import * as cdk from "aws-cdk-lib";

import { InfraStageWithDefaultSchema, resolveInfraConfig } from "../config.js";
import { BigBoiPublicStack } from "../stacks/big-boi-stack.js";

const app = new cdk.App();

const parsedStage = InfraStageWithDefaultSchema.safeParse(app.node.tryGetContext("stage"));

if (!parsedStage.success) {
  throw new Error(`Invalid CDK context "stage": ${parsedStage.error.message}`);
}

function readOptionalContext(app: cdk.App, key: string): string | undefined {
  const value: unknown = app.node.tryGetContext(key);

  return typeof value === "string" && value.trim().length > 0 ? value.trim() : undefined;
}

const stage = parsedStage.data;
const attachCustomDomains = app.node.tryGetContext("attachCustomDomains") === "true";
const config = resolveInfraConfig(stage, attachCustomDomains, {
  domain: readOptionalContext(app, "domain"),
  hostedZoneId: readOptionalContext(app, "hostedZoneId"),
  account: readOptionalContext(app, "account"),
  region: readOptionalContext(app, "region"),
  bucketPrefix: readOptionalContext(app, "bucketPrefix"),
});

new BigBoiPublicStack(app, `BigBoiPublicStack-${config.stage}`, {
  config,
  env:
    config.account !== undefined
      ? {
          account: config.account,
          region: config.region,
        }
      : {
          region: config.region,
        },
});
