import * as cdk from "aws-cdk-lib";
import { Match, Template } from "aws-cdk-lib/assertions";
import { describe, expect, it } from "vitest";

import { resolveInfraConfig } from "../src/config.js";
import { BigBoiPublicStack } from "../src/stacks/big-boi-stack.js";

function synthTemplate(stage: "staging" | "prod", attachCustomDomains: boolean): Template {
  const app = new cdk.App();
  const config = resolveInfraConfig(stage, attachCustomDomains);

  const stack = new BigBoiPublicStack(app, `TestStack-${stage}`, {
    config,
    env: {
      account: config.account,
      region: config.region,
    },
  });

  return Template.fromStack(stack);
}

describe("BigBoiPublicStack", () => {
  it("provisions zero-DB serverless public infrastructure in staging without custom domains", () => {
    const template = synthTemplate("staging", false);

    expect(template.toJSON()).toBeDefined();
    template.resourceCountIs("AWS::DynamoDB::Table", 0);
    template.resourceCountIs("AWS::Cognito::UserPool", 0);
    template.resourceCountIs("AWS::Cognito::IdentityPool", 0);
    template.resourceCountIs("AWS::SecretsManager::Secret", 0);
    template.resourceCountIs("AWS::Pipes::Pipe", 0);
    template.resourceCountIs("AWS::Events::EventBus", 0);
    template.resourceCountIs("AWS::CertificateManager::Certificate", 0);
    template.resourceCountIs("AWS::Route53::RecordSet", 0);

    template.resourceCountIs("AWS::S3::Bucket", 3);
    template.resourceCountIs("AWS::CloudFront::Distribution", 1);
    template.resourceCountIs("AWS::CloudFront::OriginAccessControl", 2);

    template.hasResourceProperties("AWS::S3::Bucket", {
      BucketName: "big-media-staging",
    });

    template.hasOutput("MediaBucketName", {
      Value: {
        Ref: Match.stringLikeRegexp("PublicSiteMediaBucket.*"),
      },
    });

    template.hasResourceProperties("AWS::IAM::ManagedPolicy", {
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({
            Sid: "ManageMediaBucket",
            Action: Match.arrayWith([
              "s3:ListBucket",
              "s3:GetObject",
              "s3:PutObject",
              "s3:DeleteObject",
              "s3:PutObjectTagging",
            ]),
          }),
          Match.objectLike({
            Sid: "ManageInterestFeedTokens",
            Action: ["ssm:GetParameter", "ssm:PutParameter"],
          }),
        ]),
      },
    });
    template.resourceCountIs("AWS::AppSync::Api", 1);
    template.resourceCountIs("AWS::AppSync::ChannelNamespace", 1);
    template.resourceCountIs("AWS::SQS::Queue", 0);
    // 1 interest-feed Lambda + 1 CDK Custom::S3AutoDeleteObjects handler in staging
    template.resourceCountIs("AWS::Lambda::Function", 2);
    template.resourceCountIs("AWS::SSM::Parameter", 1);
    template.hasOutput("InterestFeedTokensParamName", {
      Value: {
        Ref: Match.stringLikeRegexp("IngestAndBackupInterestFeedTokensParameter.*"),
      },
    });
    template.hasResourceProperties("AWS::CloudFront::Distribution", {
      DistributionConfig: {
        CacheBehaviors: Match.arrayWith([
          Match.objectLike({
            PathPattern: "/api/interest/*",
          }),
        ]),
      },
    });

    template.hasResourceProperties("AWS::Lambda::Function", {
      Architectures: ["arm64"],
      Runtime: "nodejs22.x",
      MemorySize: 256,
      Timeout: 15,
    });

    template.hasResourceProperties("AWS::Logs::LogGroup", {
      LogGroupName: "/aws/lambda/big-boi-ingest-staging",
      RetentionInDays: 7,
    });

    template.hasResourceProperties("AWS::AppSync::ChannelNamespace", {
      Name: "public",
      PublishAuthModes: [{ AuthType: "AWS_IAM" }],
      SubscribeAuthModes: [{ AuthType: "API_KEY" }, { AuthType: "AWS_IAM" }],
    });
  });

  it("attaches Route 53 records and ACM cert only for site domains when attachCustomDomains=true", () => {
    const template = synthTemplate("prod", true);

    template.resourceCountIs("AWS::Lambda::Function", 1);
    template.resourceCountIs("AWS::CertificateManager::Certificate", 1);
    template.hasResourceProperties("AWS::CertificateManager::Certificate", {
      DomainName: "datbdo.com",
      SubjectAlternativeNames: ["*.datbdo.com"],
    });

    const recordSets = template.findResources("AWS::Route53::RecordSet");

    const recordNames = Object.values(recordSets).map((resource) => {
      const props = resource["Properties"];

      if (props !== null && props !== undefined) {
        return String(props["Name"]);
      }

      return "";
    });

    expect(recordNames).toHaveLength(10);
    expect(recordNames).toContain("datbdo.com.");
    expect(recordNames).toContain("www.datbdo.com.");
    expect(recordNames).toContain("reference.datbdo.com.");
    expect(recordNames).toContain("docs.datbdo.com.");
    expect(recordNames).toContain("blogs.datbdo.com.");
    expect(recordNames).not.toContain("fleet.datbdo.com.");
    expect(recordNames).not.toContain("lighthouse.datbdo.com.");

    template.hasResourceProperties("AWS::CloudFront::Distribution", {
      DistributionConfig: {
        Aliases: Match.arrayWith([
          "datbdo.com",
          "www.datbdo.com",
          "reference.datbdo.com",
          "docs.datbdo.com",
          "blogs.datbdo.com",
        ]),
      },
    });
  });
});
