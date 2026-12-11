import * as path from "node:path";
import { fileURLToPath } from "node:url";
import * as cdk from "aws-cdk-lib";
import type * as appsync from "aws-cdk-lib/aws-appsync";
import type * as cloudfront from "aws-cdk-lib/aws-cloudfront";
import * as iam from "aws-cdk-lib/aws-iam";
import * as lambda from "aws-cdk-lib/aws-lambda";
import * as nodejs from "aws-cdk-lib/aws-lambda-nodejs";
import * as logs from "aws-cdk-lib/aws-logs";
import * as s3 from "aws-cdk-lib/aws-s3";
import * as sqs from "aws-cdk-lib/aws-sqs";
import * as ssm from "aws-cdk-lib/aws-ssm";
import { Construct } from "constructs";

import type { InfraConfig } from "../config.js";

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));

export interface IngestAndBackupConstructProps {
  readonly config: InfraConfig;
  readonly publicSiteBucket: s3.IBucket;
  readonly mediaBucket: s3.IBucket;
  readonly distribution: cloudfront.IDistribution;
  readonly eventApi: appsync.EventApi;
}

export class IngestAndBackupConstruct extends Construct {
  public readonly backupBucket: s3.Bucket;
  public readonly ingestDeadLetterQueue: sqs.Queue;
  public readonly ingestQueue: sqs.Queue;
  public readonly deviceTokensParameter: ssm.StringParameter;
  public readonly interestFeedTokensParameter: ssm.StringParameter;
  public readonly ingestFunction: nodejs.NodejsFunction;
  public readonly ingestFunctionUrl: lambda.FunctionUrl;
  public readonly lighthousePublisherPolicy: iam.ManagedPolicy;

  constructor(scope: Construct, id: string, props: IngestAndBackupConstructProps) {
    super(scope, id);

    const { config } = props;

    this.backupBucket = new s3.Bucket(this, "PrivateBackupBucket", {
      bucketName: `big-private-backup-${config.stage}`,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      enforceSSL: true,
      versioned: true,
      removalPolicy: config.stage === "prod" ? cdk.RemovalPolicy.RETAIN : cdk.RemovalPolicy.DESTROY,
      autoDeleteObjects: config.stage !== "prod",
      lifecycleRules: [
        {
          id: "expire-ingest-staging-media",
          prefix: "ingest-tmp/",
          expiration: cdk.Duration.days(7),
          enabled: true,
        },
        {
          id: "expire-old-backup-versions",
          noncurrentVersionExpiration: cdk.Duration.days(30),
          enabled: true,
        },
      ],
    });

    this.ingestDeadLetterQueue = new sqs.Queue(this, "IngestDeadLetterQueue", {
      queueName: `big-ingest-dlq-${config.stage}`,
      retentionPeriod: cdk.Duration.days(14),
      encryption: sqs.QueueEncryption.SQS_MANAGED,
    });

    this.ingestQueue = new sqs.Queue(this, "IngestQueue", {
      queueName: `big-ingest-queue-${config.stage}`,
      retentionPeriod: cdk.Duration.days(14),
      receiveMessageWaitTime: cdk.Duration.seconds(20),
      visibilityTimeout: cdk.Duration.seconds(60),
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      deadLetterQueue: {
        queue: this.ingestDeadLetterQueue,
        maxReceiveCount: 5,
      },
    });

    this.deviceTokensParameter = new ssm.StringParameter(this, "DeviceTokensParameter", {
      parameterName: `/big-boi/${config.stage}/ingest-device-tokens`,
      stringValue: "UNCONFIGURED",
      description: "Comma-separated revocable Bearer tokens for off-VPN mobile share-target",
      tier: ssm.ParameterTier.STANDARD,
    });

    this.interestFeedTokensParameter = new ssm.StringParameter(
      this,
      "InterestFeedTokensParameter",
      {
        parameterName: `/big-boi/${config.stage}/interest-feed-tokens`,
        stringValue: "UNCONFIGURED",
        description: "Comma-separated revocable tokens for private Interest RSS/JSON feed access",
        tier: ssm.ParameterTier.STANDARD,
      },
    );

    const ingestLogGroup = new logs.LogGroup(this, "IngestLambdaLogGroup", {
      logGroupName: `/aws/lambda/big-boi-ingest-${config.stage}`,
      retention: logs.RetentionDays.ONE_WEEK,
      removalPolicy: config.stage === "prod" ? cdk.RemovalPolicy.RETAIN : cdk.RemovalPolicy.DESTROY,
    });

    this.ingestFunction = new nodejs.NodejsFunction(this, "IngestFunction", {
      functionName: `big-boi-ingest-${config.stage}`,
      entry: path.join(CURRENT_DIR, "../lambdas/ingest.ts"),
      handler: "handler",
      runtime: lambda.Runtime.NODEJS_22_X,
      architecture: lambda.Architecture.ARM_64,
      memorySize: 256,
      timeout: cdk.Duration.seconds(15),
      logGroup: ingestLogGroup,
      environment: {
        INGEST_QUEUE_URL: this.ingestQueue.queueUrl,
        BACKUP_BUCKET_NAME: this.backupBucket.bucketName,
        DEVICE_TOKENS_PARAM_NAME: this.deviceTokensParameter.parameterName,
        INTEREST_FEED_TOKENS_PARAM_NAME: this.interestFeedTokensParameter.parameterName,
      },
      bundling: {
        format: nodejs.OutputFormat.ESM,
        minify: true,
        sourceMap: true,
        target: "node22",
      },
    });

    this.ingestQueue.grantSendMessages(this.ingestFunction);
    this.backupBucket.grantPut(this.ingestFunction, "ingest-tmp/*");
    this.backupBucket.grantRead(this.ingestFunction, "private-feeds/*");
    this.deviceTokensParameter.grantRead(this.ingestFunction);
    this.interestFeedTokensParameter.grantRead(this.ingestFunction);

    this.ingestFunctionUrl = this.ingestFunction.addFunctionUrl({
      authType: lambda.FunctionUrlAuthType.NONE,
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
          sid: "ConsumeIngestQueue",
          actions: [
            "sqs:ReceiveMessage",
            "sqs:DeleteMessage",
            "sqs:ChangeMessageVisibility",
            "sqs:GetQueueAttributes",
          ],
          resources: [this.ingestQueue.queueArn],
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
        new iam.PolicyStatement({
          sid: "ManageInterestFeedTokens",
          actions: ["ssm:GetParameter", "ssm:PutParameter"],
          resources: [this.interestFeedTokensParameter.parameterArn],
        }),
      ],
    });
  }
}
