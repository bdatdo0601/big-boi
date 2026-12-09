import * as cdk from "aws-cdk-lib";
import * as appsync from "aws-cdk-lib/aws-appsync";
import { Construct } from "constructs";

import type { InfraConfig } from "../config.js";

export interface RealtimeEventsConstructProps {
  readonly config: InfraConfig;
}

export class RealtimeEventsConstruct extends Construct {
  public readonly eventApi: appsync.EventApi;
  public readonly publicNamespace: appsync.ChannelNamespace;

  constructor(scope: Construct, id: string, props: RealtimeEventsConstructProps) {
    super(scope, id);

    const { config } = props;

    this.eventApi = new appsync.EventApi(this, "EventApi", {
      apiName: `big-boi-events-${config.stage}`,
      authorizationConfig: {
        authProviders: [
          {
            authorizationType: appsync.AppSyncAuthorizationType.API_KEY,
            apiKeyConfig: {
              name: "PublicSubscribeKey",
              description: "Read-only subscription key for public event and reference channels",
              expires: cdk.Expiration.after(cdk.Duration.days(365)),
            },
          },
          {
            authorizationType: appsync.AppSyncAuthorizationType.IAM,
          },
        ],
        connectionAuthModeTypes: [
          appsync.AppSyncAuthorizationType.API_KEY,
          appsync.AppSyncAuthorizationType.IAM,
        ],
        defaultPublishAuthModeTypes: [appsync.AppSyncAuthorizationType.IAM],
        defaultSubscribeAuthModeTypes: [
          appsync.AppSyncAuthorizationType.API_KEY,
          appsync.AppSyncAuthorizationType.IAM,
        ],
      },
    });

    this.publicNamespace = this.eventApi.addChannelNamespace("public", {
      authorizationConfig: {
        publishAuthModeTypes: [appsync.AppSyncAuthorizationType.IAM],
        subscribeAuthModeTypes: [
          appsync.AppSyncAuthorizationType.API_KEY,
          appsync.AppSyncAuthorizationType.IAM,
        ],
      },
    });
  }
}
