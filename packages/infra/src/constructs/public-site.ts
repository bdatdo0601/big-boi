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

import type { InfraConfig } from "../config.js";

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));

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
      bucketName: `big-public-site-${config.stage}`,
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
      bucketName: `big-media-${config.stage}`,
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

    this.routerFunction = new cloudfront.Function(this, "SubdomainRouterFunction", {
      functionName: `big-boi-router-${config.stage}`,
      runtime: cloudfront.FunctionRuntime.JS_2_0,
      code: cloudfront.FunctionCode.fromFile({
        filePath: path.join(CURRENT_DIR, "../functions/router.js"),
      }),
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
        "/_astro/*": {
          origin: s3Origin,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: immutableAssetCachePolicy,
          responseHeadersPolicy: securityHeadersPolicy,
        },
        "/assets/*": {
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
      },
      errorResponses: [
        {
          httpStatus: 404,
          responseHttpStatus: 404,
          responsePagePath: "/404.html",
          ttl: cdk.Duration.minutes(1),
        },
      ],
    });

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

  public addIngestBehavior(ingestOrigin: cloudfront.IOrigin): void {
    this.distribution.addBehavior("/api/ingest/*", ingestOrigin, {
      allowedMethods: cloudfront.AllowedMethods.ALLOW_ALL,
      viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
      cachePolicy: cloudfront.CachePolicy.CACHING_DISABLED,
      originRequestPolicy: cloudfront.OriginRequestPolicy.ALL_VIEWER_EXCEPT_HOST_HEADER,
    });
  }

  public addInterestFeedBehavior(feedOrigin: cloudfront.IOrigin): void {
    this.distribution.addBehavior("/api/interest/*", feedOrigin, {
      allowedMethods: cloudfront.AllowedMethods.ALLOW_GET_HEAD_OPTIONS,
      viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
      cachePolicy: cloudfront.CachePolicy.CACHING_DISABLED,
      originRequestPolicy: cloudfront.OriginRequestPolicy.ALL_VIEWER_EXCEPT_HOST_HEADER,
    });
  }
}
