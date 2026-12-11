import * as cdk from "aws-cdk-lib";
import { Match, Template } from "aws-cdk-lib/assertions";
import { describe, expect, it } from "vitest";
import { z } from "zod";

import { InfraStageWithDefaultSchema, resolveInfraConfig } from "../src/config.js";
import { BigBoiPublicStack } from "../src/stacks/big-boi-stack.js";

const CloudFrontDistributionResourceSchema = z.object({
  Properties: z.object({
    DistributionConfig: z.object({
      CacheBehaviors: z.array(
        z.object({
          PathPattern: z.string(),
          ResponseHeadersPolicyId: z.object({ Ref: z.string() }).optional(),
        }),
      ),
    }),
  }),
});

const BucketPolicyStatementSchema = z.object({
  Effect: z.string(),
  Action: z.union([z.string(), z.array(z.string())]),
  Condition: z
    .object({
      Bool: z
        .object({
          "aws:SecureTransport": z.string().optional(),
        })
        .optional(),
    })
    .optional(),
});

const BucketPolicyResourceSchema = z.object({
  Properties: z.object({
    Bucket: z.object({ Ref: z.string() }),
    PolicyDocument: z.object({
      Statement: z.array(BucketPolicyStatementSchema),
    }),
  }),
});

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

    for (const bucketName of [
      "big-public-site-staging",
      "big-media-staging",
      "big-private-backup-staging",
    ]) {
      template.hasResourceProperties("AWS::S3::Bucket", {
        BucketName: bucketName,
        PublicAccessBlockConfiguration: {
          BlockPublicAcls: true,
          BlockPublicPolicy: true,
          IgnorePublicAcls: true,
          RestrictPublicBuckets: true,
        },
      });
    }

    template.hasResourceProperties("AWS::S3::Bucket", {
      BucketName: "big-private-backup-staging",
      LifecycleConfiguration: {
        Rules: Match.arrayWith([
          Match.objectLike({
            Id: "abort-incomplete-multipart-uploads",
            AbortIncompleteMultipartUpload: { DaysAfterInitiation: 7 },
            Status: "Enabled",
          }),
        ]),
      },
    });

    const bucketPolicies = template.findResources("AWS::S3::BucketPolicy");
    expect(Object.keys(bucketPolicies)).toHaveLength(3);

    for (const policyResource of Object.values(bucketPolicies)) {
      const parsedPolicy = BucketPolicyResourceSchema.parse(policyResource);

      const hasSslDeny = parsedPolicy.Properties.PolicyDocument.Statement.some(
        (stmt) =>
          stmt.Effect === "Deny" &&
          stmt.Action === "s3:*" &&
          stmt.Condition?.Bool?.["aws:SecureTransport"] === "false",
      );

      expect(hasSslDeny).toBe(true);
    }

    template.hasResourceProperties("AWS::S3::BucketPolicy", {
      Bucket: {
        Ref: Match.stringLikeRegexp("PublicSiteMediaBucket.*"),
      },
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({
            Effect: "Allow",
            Action: "s3:GetObject",
            Principal: { Service: "cloudfront.amazonaws.com" },
            Resource: {
              "Fn::Join": [
                "",
                [
                  {
                    "Fn::GetAtt": [Match.stringLikeRegexp("PublicSiteMediaBucket.*"), "Arn"],
                  },
                  "/public/*",
                ],
              ],
            },
          }),
        ]),
      },
    });

    template.hasResourceProperties("AWS::CloudFront::ResponseHeadersPolicy", {
      ResponseHeadersPolicyConfig: {
        Name: "big-boi-security-headers-staging",
        CustomHeadersConfig: {
          Items: Match.arrayWith([
            Match.objectLike({
              Header: "Permissions-Policy",
              Value: "camera=(), microphone=(), geolocation=()",
              Override: true,
            }),
          ]),
        },
      },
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
        ]),
      },
    });
    template.resourceCountIs("AWS::AppSync::Api", 1);
    template.resourceCountIs("AWS::AppSync::ChannelNamespace", 1);
    template.resourceCountIs("AWS::SQS::Queue", 0);
    // Only CDK Custom::S3AutoDeleteObjects handler in staging
    template.resourceCountIs("AWS::Lambda::Function", 1);
    template.resourceCountIs("AWS::SSM::Parameter", 0);
    template.resourceCountIs("AWS::Logs::LogGroup", 0);
    template.hasResourceProperties("AWS::CloudFront::Distribution", {
      DistributionConfig: {
        CacheBehaviors: Match.arrayWith([
          Match.objectLike({
            PathPattern: "/images/*",
          }),
        ]),
        CustomErrorResponses: Match.arrayWith([
          Match.objectLike({
            ErrorCode: 403,
            ResponseCode: 404,
            ResponsePagePath: "/404.html",
          }),
          Match.objectLike({
            ErrorCode: 404,
            ResponseCode: 404,
            ResponsePagePath: "/404.html",
          }),
        ]),
      },
    });

    const distributions = Object.values(template.findResources("AWS::CloudFront::Distribution"));
    const dist = CloudFrontDistributionResourceSchema.parse(distributions[0]);

    const pathPatterns = dist.Properties.DistributionConfig.CacheBehaviors.map(
      (behavior) => behavior.PathPattern,
    );

    expect(pathPatterns).toContain("/images/*");
    expect(pathPatterns).not.toContain("/_astro/*");

    template.hasResourceProperties("AWS::AppSync::ChannelNamespace", {
      Name: "public",
      PublishAuthModes: [{ AuthType: "AWS_IAM" }],
      SubscribeAuthModes: [{ AuthType: "API_KEY" }, { AuthType: "AWS_IAM" }],
    });
  });

  it("attaches Route 53 records and ACM cert only for site domains when attachCustomDomains=true", () => {
    const template = synthTemplate("prod", true);

    template.resourceCountIs("AWS::Lambda::Function", 0);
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

  it("rejects custom domains in staging and invalid CDK stage context", () => {
    expect(() => resolveInfraConfig("staging", true)).toThrow(
      "attachCustomDomains=true is only allowed when stage=prod",
    );

    const defaulted = InfraStageWithDefaultSchema.safeParse(undefined);
    expect(defaulted.success).toBe(true);

    const invalid = InfraStageWithDefaultSchema.safeParse("production");
    expect(invalid.success).toBe(false);
  });
});
