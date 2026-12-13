import * as cdk from "aws-cdk-lib";
import type * as appsync from "aws-cdk-lib/aws-appsync";
import type * as cloudfront from "aws-cdk-lib/aws-cloudfront";
import * as iam from "aws-cdk-lib/aws-iam";
import * as s3 from "aws-cdk-lib/aws-s3";
import { Construct } from "constructs";

import type { InfraConfig } from "../config.js";

export interface IngestAndBackupConstructProps {
  readonly config: InfraConfig;
  readonly publicSiteBucket: s3.IBucket;
  readonly mediaBucket: s3.IBucket;
  readonly distribution: cloudfront.IDistribution;
  readonly eventApi: appsync.EventApi;
}

export class IngestAndBackupConstruct extends Construct {
  public readonly backupBucket: s3.Bucket;
  public readonly lighthousePublisherPolicy: iam.ManagedPolicy;

  constructor(scope: Construct, id: string, props: IngestAndBackupConstructProps) {
    super(scope, id);

    const { config } = props;

    this.backupBucket = new s3.Bucket(this, "PrivateBackupBucket", {
      bucketName:
        config.bucketPrefix !== undefined
          ? `${config.bucketPrefix}-private-backup-${config.stage}`
          : undefined,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      enforceSSL: true,
      versioned: true,
      removalPolicy: config.stage === "prod" ? cdk.RemovalPolicy.RETAIN : cdk.RemovalPolicy.DESTROY,
      autoDeleteObjects: config.stage !== "prod",
      lifecycleRules: [
        {
          id: "abort-incomplete-multipart-uploads",
          abortIncompleteMultipartUploadAfter: cdk.Duration.days(7),
          enabled: true,
        },
        {
          id: "expire-old-backup-versions",
          noncurrentVersionExpiration: cdk.Duration.days(30),
          enabled: true,
        },
      ],
    });

    const stack = cdk.Stack.of(this);

    const distributionArn = stack.formatArn({
      service: "cloudfront",
      region: "",
      account: stack.account,
      resource: "distribution",
      resourceName: props.distribution.distributionId,
    });

    this.lighthousePublisherPolicy = new iam.ManagedPolicy(this, "LighthousePublisherPolicy", {
      managedPolicyName: `BigBoiLighthousePublisherPolicy-${config.stage}`,
      description: "Least-privilege policy for the Fleet Lighthouse big-boi daemon",
      statements: [
        new iam.PolicyStatement({
          sid: "SyncPublicSiteBucket",
          actions: ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
          resources: [props.publicSiteBucket.bucketArn, props.publicSiteBucket.arnForObjects("*")],
        }),
        new iam.PolicyStatement({
          sid: "InvalidatePublicDistribution",
          actions: ["cloudfront:CreateInvalidation"],
          resources: [distributionArn],
        }),
        new iam.PolicyStatement({
          sid: "PublishAppSyncPublicEvents",
          actions: ["appsync:EventPublish"],
          resources: [props.eventApi.apiArn, `${props.eventApi.apiArn}/*`],
        }),
        new iam.PolicyStatement({
          sid: "ManagePrivateBackupBucket",
          actions: ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
          resources: [this.backupBucket.bucketArn, this.backupBucket.arnForObjects("*")],
        }),
        new iam.PolicyStatement({
          sid: "ManageMediaBucket",
          actions: [
            "s3:ListBucket",
            "s3:GetObject",
            "s3:PutObject",
            "s3:DeleteObject",
            "s3:PutObjectTagging",
          ],
          resources: [props.mediaBucket.bucketArn, props.mediaBucket.arnForObjects("*")],
        }),
      ],
    });
  }
}
