import * as cdk from "aws-cdk-lib";

import { InfraStageWithDefaultSchema, resolveInfraConfig } from "../config.js";
import { BigBoiPublicStack } from "../stacks/big-boi-stack.js";

const app = new cdk.App();

const parsedStage = InfraStageWithDefaultSchema.safeParse(app.node.tryGetContext("stage"));

if (!parsedStage.success) {
  throw new Error(`Invalid CDK context "stage": ${parsedStage.error.message}`);
}

const stage = parsedStage.data;
const attachCustomDomains = app.node.tryGetContext("attachCustomDomains") === "true";
const config = resolveInfraConfig(stage, attachCustomDomains);

new BigBoiPublicStack(app, `BigBoiPublicStack-${config.stage}`, {
  config,
  env: {
    account: config.account,
    region: config.region,
  },
});
