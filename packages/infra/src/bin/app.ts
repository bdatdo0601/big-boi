import * as cdk from "aws-cdk-lib";

import { InfraStageSchema, resolveInfraConfig } from "../config.js";
import { BigBoiPublicStack } from "../stacks/big-boi-stack.js";

const app = new cdk.App();

const parsedStage = InfraStageSchema.safeParse(app.node.tryGetContext("stage"));
const stage = parsedStage.success ? parsedStage.data : "staging";
const attachCustomDomains = app.node.tryGetContext("attachCustomDomains") === "true";
const config = resolveInfraConfig(stage, attachCustomDomains);

new BigBoiPublicStack(app, `BigBoiPublicStack-${config.stage}`, {
  config,
  env: {
    account: config.account,
    region: config.region,
  },
});
