import * as cdk from "aws-cdk-lib";
import * as origins from "aws-cdk-lib/aws-cloudfront-origins";
import type { Construct } from "constructs";

import type { InfraConfig } from "../config.js";
import { IngestAndBackupConstruct } from "../constructs/ingest-and-backup.js";
import { PublicSiteConstruct } from "../constructs/public-site.js";
import { RealtimeEventsConstruct } from "../constructs/realtime-events.js";

export interface BigBoiPublicStackProps extends cdk.StackProps {
  readonly config: InfraConfig;
}

export class BigBoiPublicStack extends cdk.Stack {
  public readonly publicSite: PublicSiteConstruct;
  public readonly realtimeEvents: RealtimeEventsConstruct;
  public readonly ingestAndBackup: IngestAndBackupConstruct;

  constructor(scope: Construct, id: string, props: BigBoiPublicStackProps) {
    super(scope, id, props);

    const { config } = props;

    this.publicSite = new PublicSiteConstruct(this, "PublicSite", { config });
    this.realtimeEvents = new RealtimeEventsConstruct(this, "RealtimeEvents", { config });
    this.ingestAndBackup = new IngestAndBackupConstruct(this, "IngestAndBackup", {
      config,
      publicSiteBucket: this.publicSite.siteBucket,
      mediaBucket: this.publicSite.mediaBucket,
      distribution: this.publicSite.distribution,
      eventApi: this.realtimeEvents.eventApi,
    });

    const ingestOrigin = new origins.FunctionUrlOrigin(this.ingestAndBackup.ingestFunctionUrl);
    this.publicSite.addIngestBehavior(ingestOrigin);
    this.publicSite.addInterestFeedBehavior(ingestOrigin);

    new cdk.CfnOutput(this, "PublicSiteBucketName", {
      value: this.publicSite.siteBucket.bucketName,
    });

    new cdk.CfnOutput(this, "MediaBucketName", {
      value: this.publicSite.mediaBucket.bucketName,
    });

    new cdk.CfnOutput(this, "DistributionId", {
      value: this.publicSite.distribution.distributionId,
    });

    new cdk.CfnOutput(this, "DistributionDomainName", {
      value: this.publicSite.distribution.distributionDomainName,
    });

    new cdk.CfnOutput(this, "AppSyncEventsApiId", {
      value: this.realtimeEvents.eventApi.apiId,
    });

    const publicSubscribeKey = this.realtimeEvents.eventApi.apiKeys["PublicSubscribeKey"];

    if (publicSubscribeKey !== undefined) {
      new cdk.CfnOutput(this, "AppSyncEventsApiKey", {
        value: publicSubscribeKey.attrApiKey,
      });
    }

    new cdk.CfnOutput(this, "AppSyncEventsHttpDns", {
      value: this.realtimeEvents.eventApi.httpDns,
    });

    new cdk.CfnOutput(this, "AppSyncEventsRealtimeDns", {
      value: this.realtimeEvents.eventApi.realtimeDns,
    });

    new cdk.CfnOutput(this, "IngestQueueUrl", {
      value: this.ingestAndBackup.ingestQueue.queueUrl,
    });

    new cdk.CfnOutput(this, "IngestFunctionUrl", {
      value: this.ingestAndBackup.ingestFunctionUrl.url,
    });

    new cdk.CfnOutput(this, "BackupBucketName", {
      value: this.ingestAndBackup.backupBucket.bucketName,
    });

    new cdk.CfnOutput(this, "InterestFeedTokensParamName", {
      value: this.ingestAndBackup.interestFeedTokensParameter.parameterName,
    });

    new cdk.CfnOutput(this, "LighthousePublisherPolicyArn", {
      value: this.ingestAndBackup.lighthousePublisherPolicy.managedPolicyArn,
    });

    cdk.Tags.of(this).add("Project", "BigBoiV2");
    cdk.Tags.of(this).add("Stage", config.stage);
  }
}
