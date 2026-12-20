import * as fs from "node:fs";
import * as path from "node:path";
import { fileURLToPath } from "node:url";
import * as cdk from "aws-cdk-lib";
import * as acm from "aws-cdk-lib/aws-certificatemanager";
import * as cloudfront from "aws-cdk-lib/aws-cloudfront";
import * as origins from "aws-cdk-lib/aws-cloudfront-origins";
import * as route53 from "aws-cdk-lib/aws-route53";
import * as targets from "aws-cdk-lib/aws-route53-targets";
import * as s3 from "aws-cdk-lib/aws-s3";
import { Construct } from "constructs";
import { z } from "zod";

import type { InfraConfig } from "../config.js";

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));

const PolicyStatementProbeSchema = z.object({
  Effect: z.string().optional(),
  Principal: z
    .object({
      Service: z.union([z.string(), z.array(z.string())]).optional(),
    })
    .optional(),
});

const PolicyDocumentProbeSchema = z.object({
  Statement: z.array(PolicyStatementProbeSchema),
});

export interface PublicSiteConstructProps {
  readonly config: InfraConfig;
}

export class PublicSiteConstruct extends Construct {
  public readonly siteBucket: s3.Bucket;
  public readonly mediaBucket: s3.Bucket;
  public readonly distribution: cloudfront.Distribution;
  public readonly routerFunction: cloudfront.Function;
  public readonly certificate?: acm.Certificate;

  constructor(scope: Construct, id: string, props: PublicSiteConstructProps) {
    super(scope, id);

    const { config } = props;

    this.siteBucket = new s3.Bucket(this, "SiteBucket", {
      bucketName:
        config.bucketPrefix !== undefined
          ? `${config.bucketPrefix}-public-site-${config.stage}`
          : undefined,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      enforceSSL: true,
      removalPolicy: config.stage === "prod" ? cdk.RemovalPolicy.RETAIN : cdk.RemovalPolicy.DESTROY,
      autoDeleteObjects: config.stage !== "prod",
      lifecycleRules: [
        {
          id: "abort-incomplete-multipart-uploads",
          abortIncompleteMultipartUploadAfter: cdk.Duration.days(7),
          enabled: true,
        },
      ],
    });

    this.mediaBucket = new s3.Bucket(this, "MediaBucket", {
      bucketName:
        config.bucketPrefix !== undefined
          ? `${config.bucketPrefix}-media-${config.stage}`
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
          id: "expire-noncurrent-media-versions",
          noncurrentVersionExpiration: cdk.Duration.days(30),
          enabled: true,
        },
        {
          id: "expire-soft-deleted-media",
          tagFilters: { status: "deleted" },
          expiration: cdk.Duration.days(14),
          enabled: true,
        },
      ],
    });

    const routerSource = fs.readFileSync(path.join(CURRENT_DIR, "../functions/router.js"), "utf8");
    const renderedRouterCode = routerSource.replaceAll("__BIGBOI_ROOT_DOMAIN__", config.rootDomain);

    this.routerFunction = new cloudfront.Function(this, "SubdomainRouterFunction", {
      functionName: `big-boi-router-${config.stage}`,
      runtime: cloudfront.FunctionRuntime.JS_2_0,
      code: cloudfront.FunctionCode.fromInline(renderedRouterCode),
    });

    const securityHeadersPolicy = new cloudfront.ResponseHeadersPolicy(
      this,
      "SecurityHeadersPolicy",
      {
        responseHeadersPolicyName: `big-boi-security-headers-${config.stage}`,
        securityHeadersBehavior: {
          contentTypeOptions: { override: true },
          frameOptions: {
            frameOption: cloudfront.HeadersFrameOption.SAMEORIGIN,
            override: true,
          },
          referrerPolicy: {
            referrerPolicy: cloudfront.HeadersReferrerPolicy.STRICT_ORIGIN_WHEN_CROSS_ORIGIN,
            override: true,
          },
          strictTransportSecurity: {
            accessControlMaxAge: cdk.Duration.days(365),
            includeSubdomains: true,
            preload: true,
            override: true,
          },
        },
        customHeadersBehavior: {
          customHeaders: [
            {
              header: "Permissions-Policy",
              value: "camera=(), microphone=(), geolocation=()",
              override: true,
            },
          ],
        },
      },
    );

    const staticHtmlCachePolicy = new cloudfront.CachePolicy(this, "StaticHtmlCachePolicy", {
      cachePolicyName: `big-boi-static-html-${config.stage}`,
      defaultTtl: cdk.Duration.minutes(5),
      minTtl: cdk.Duration.seconds(0),
      maxTtl: cdk.Duration.hours(1),
      enableAcceptEncodingBrotli: true,
      enableAcceptEncodingGzip: true,
    });

    const immutableAssetCachePolicy = new cloudfront.CachePolicy(
      this,
      "ImmutableAssetCachePolicy",
      {
        cachePolicyName: `big-boi-immutable-assets-${config.stage}`,
        defaultTtl: cdk.Duration.days(365),
        minTtl: cdk.Duration.days(30),
        maxTtl: cdk.Duration.days(365),
        enableAcceptEncodingBrotli: true,
        enableAcceptEncodingGzip: true,
      },
    );

    const liveDataCachePolicy = new cloudfront.CachePolicy(this, "LiveDataCachePolicy", {
      cachePolicyName: `big-boi-live-data-${config.stage}`,
      defaultTtl: cdk.Duration.seconds(30),
      minTtl: cdk.Duration.seconds(0),
      maxTtl: cdk.Duration.seconds(60),
      enableAcceptEncodingBrotli: true,
      enableAcceptEncodingGzip: true,
    });

    const s3Origin = origins.S3BucketOrigin.withOriginAccessControl(this.siteBucket);

    const mediaOrigin = origins.S3BucketOrigin.withOriginAccessControl(this.mediaBucket, {
      originPath: "/public",
    });

    let hostedZone: route53.IHostedZone | undefined;
    let domainNames: string[] | undefined;

    if (config.attachCustomDomains) {
      hostedZone = route53.HostedZone.fromHostedZoneAttributes(this, "RootHostedZone", {
        hostedZoneId: config.hostedZoneId,
        zoneName: config.rootDomain,
      });

      this.certificate = new acm.Certificate(this, "SiteCertificate", {
        domainName: config.rootDomain,
        subjectAlternativeNames: [`*.${config.rootDomain}`],
        validation: acm.CertificateValidation.fromDns(hostedZone),
      });

      domainNames = [config.rootDomain];

      for (const subdomain of config.siteSubdomains) {
        domainNames.push(`${subdomain}.${config.rootDomain}`);
      }
    }

    this.distribution = new cloudfront.Distribution(this, "Distribution", {
      comment: `Big Boi v2 public site (${config.stage})`,
      defaultRootObject: "index.html",
      minimumProtocolVersion:
        this.certificate !== undefined
          ? cloudfront.SecurityPolicyProtocol.TLS_V1_2_2021
          : undefined,
      httpVersion: cloudfront.HttpVersion.HTTP2_AND_3,
      priceClass: cloudfront.PriceClass.PRICE_CLASS_100,
      domainNames,
      certificate: this.certificate,
      defaultBehavior: {
        origin: s3Origin,
        viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
        cachePolicy: staticHtmlCachePolicy,
        responseHeadersPolicy: securityHeadersPolicy,
        functionAssociations: [
          {
            function: this.routerFunction,
            eventType: cloudfront.FunctionEventType.VIEWER_REQUEST,
          },
        ],
      },
      additionalBehaviors: {
        "/assets/*": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: immutableAssetCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/images/*": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: immutableAssetCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/media/*": {
          origin: mediaOrigin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: immutableAssetCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/data/*": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: liveDataCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/interest/rss.xml": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: liveDataCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/interest/feed.json": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: liveDataCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
      },
      // SiteBucket uses least-privilege OAC (s3:GetObject only, without s3:ListBucket) so
      // /assets/, /images/, and /data/ cannot expose S3 XML directory listings. Missing S3
      // keys therefore return 403 AccessDenied, which we map to /404.html (HTTP 404).
      // CloudFront CustomErrorResponses are distribution-wide, so missing routes render /404.html.
      errorResponses: [
        {
          httpStatus: 403,
          responseHttpStatus: 404,
          responsePagePath: "/404.html",
          ttl: cdk.Duration.minutes(1),
        },
        {
          httpStatus: 404,
          responseHttpStatus: 404,
          responsePagePath: "/404.html",
          ttl: cdk.Duration.minutes(1),
        },
      ],
    });

    this.restrictMediaBucketOacToPublicPrefix();

    if (hostedZone !== undefined) {
      const target = route53.RecordTarget.fromAlias(
        new targets.CloudFrontTarget(this.distribution),
      );

      new route53.ARecord(this, "RootARecord", {
        zone: hostedZone,
        target,
      });

      new route53.AaaaRecord(this, "RootAaaaRecord", {
        zone: hostedZone,
        target,
      });

      for (const subdomain of config.siteSubdomains) {
        new route53.ARecord(this, `SubdomainARecord-${subdomain}`, {
          zone: hostedZone,
          recordName: subdomain,
          target,
        });

        new route53.AaaaRecord(this, `SubdomainAaaaRecord-${subdomain}`, {
          zone: hostedZone,
          recordName: subdomain,
          target,
        });
      }
    }
  }
  private restrictMediaBucketOacToPublicPrefix(): void {
    const cfnPolicy = this.mediaBucket.policy?.node.defaultChild;

    if (this.mediaBucket.policy === undefined || !(cfnPolicy instanceof s3.CfnBucketPolicy)) {
      throw new Error("Expected MediaBucket to have a CfnBucketPolicy for OAC restriction");
    }

    const resolvedDoc = PolicyDocumentProbeSchema.parse(
      cdk.Stack.of(this).resolve(this.mediaBucket.policy.document),
    );

    const oacIndices: number[] = [];

    for (let i = 0; i < resolvedDoc.Statement.length; i += 1) {
      const stmt = resolvedDoc.Statement[i];

      if (stmt === undefined) {
        continue;
      }

      const servicePrincipal = stmt.Principal?.Service;

      const isCloudFrontService =
        servicePrincipal === "cloudfront.amazonaws.com" ||
        (Array.isArray(servicePrincipal) && servicePrincipal.includes("cloudfront.amazonaws.com"));

      if (stmt.Effect === "Allow" && isCloudFrontService) {
        oacIndices.push(i);
      }
    }

    if (oacIndices.length !== 1 || oacIndices[0] === undefined) {
      throw new Error(
        `Expected exactly 1 CloudFront OAC policy statement on MediaBucket, found ${String(oacIndices.length)}`,
      );
    }

    // S3BucketOrigin.withOriginAccessControl defaults to /* even with originPath: "/public".
    // Restrict the synthesized OAC statement strictly to /public/* so CloudFront cannot read private/*.
    cfnPolicy.addPropertyOverride(
      `PolicyDocument.Statement.${String(oacIndices[0])}.Resource`,
      cdk.Fn.join("", [this.mediaBucket.bucketArn, "/public/*"]),
    );
  }
}
