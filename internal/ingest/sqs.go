package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
)

// PolledMessage represents one SQS queue message.
type PolledMessage struct {
	MessageID     string
	ReceiptHandle string
	Body          string
}

// SQSClient abstracts SQS polling and deletion.
type SQSClient interface {
	ReceiveMessages(ctx context.Context, queueURL string, maxMessages int32) ([]PolledMessage, error)
	DeleteMessage(ctx context.Context, queueURL, receiptHandle string) error
}

// S3ObjectDownloader downloads uploaded mobile-share attachments from the backup bucket.
type S3ObjectDownloader interface {
	DownloadObject(ctx context.Context, bucket, key string) ([]byte, error)
}

// AWSSQSClient implements SQSClient using AWS SDK v2.
type AWSSQSClient struct {
	client *sqs.Client
}

// NewAWSSQSClient initializes an SQS client for region.
func NewAWSSQSClient(ctx context.Context, region string) (*AWSSQSClient, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &AWSSQSClient{client: sqs.NewFromConfig(cfg)}, nil
}

// ReceiveMessages long-polls SQS for up to maxMessages.
func (c *AWSSQSClient) ReceiveMessages(ctx context.Context, queueURL string, maxMessages int32) ([]PolledMessage, error) {
	resp, err := c.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl:            aws.String(queueURL),
		MaxNumberOfMessages: maxMessages,
		WaitTimeSeconds:     20,
	})
	if err != nil {
		return nil, err
	}
	out := make([]PolledMessage, 0, len(resp.Messages))
	for _, m := range resp.Messages {
		if m.MessageId != nil && m.ReceiptHandle != nil && m.Body != nil {
			out = append(out, PolledMessage{
				MessageID:     *m.MessageId,
				ReceiptHandle: *m.ReceiptHandle,
				Body:          *m.Body,
			})
		}
	}
	return out, nil
}

// DeleteMessage deletes a processed SQS message.
func (c *AWSSQSClient) DeleteMessage(ctx context.Context, queueURL, receiptHandle string) error {
	_, err := c.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{
		QueueUrl:      aws.String(queueURL),
		ReceiptHandle: aws.String(receiptHandle),
	})
	return err
}

// AWSS3Downloader implements S3ObjectDownloader using AWS SDK v2.
type AWSS3Downloader struct {
	client *s3.Client
}

// NewAWSS3Downloader initializes an S3 downloader for region.
func NewAWSS3Downloader(ctx context.Context, region string) (*AWSS3Downloader, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &AWSS3Downloader{client: s3.NewFromConfig(cfg)}, nil
}

// DownloadObject fetches raw bytes from s3://bucket/key.
func (d *AWSS3Downloader) DownloadObject(ctx context.Context, bucket, key string) ([]byte, error) {
	resp, err := d.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(io.LimitReader(resp.Body, 50<<20))
}

type ingestEnvelope struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	ReceivedAt string `json:"receivedAt"`
	Payload    struct {
		URL        string   `json:"url"`
		Title      string   `json:"title"`
		Text       string   `json:"text"`
		Tags       []string `json:"tags"`
		Visibility string   `json:"visibility"`
		MediaKeys  []string `json:"mediaKeys"`
		SharedAt   string   `json:"sharedAt"`
	} `json:"payload"`
}

// WorkerDeps configures ProcessBatch.
type WorkerDeps struct {
	SQS            SQSClient
	Downloader     S3ObjectDownloader
	Repo           *store.Repository
	MediaDir       string
	BackupBucket   string
	QueueURL       string
	HEICConverter  media.HEICConverter
	FleetEmitter   publish.FleetEventEmitter
	OnPublicChange func(reason string)
	HTTPClient     *http.Client
	Now            func() time.Time
}

// BatchResult reports how many SQS messages succeeded or failed.
type BatchResult struct {
	Processed int
	Failed    int
}

// ProcessBatch polls up to 10 messages from SQS and saves shared references/artifacts.
func ProcessBatch(ctx context.Context, deps WorkerDeps) (BatchResult, error) {
	msgs, err := deps.SQS.ReceiveMessages(ctx, deps.QueueURL, 10)
	if err != nil {
		return BatchResult{}, err
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	var res BatchResult
	for _, msg := range msgs {
		if err := processOne(ctx, deps, msg, nowFn); err != nil {
			res.Failed++
			continue
		}
		if err := deps.SQS.DeleteMessage(ctx, deps.QueueURL, msg.ReceiptHandle); err != nil {
			res.Failed++
			continue
		}
		res.Processed++
	}
	return res, nil
}

func processOne(ctx context.Context, deps WorkerDeps, msg PolledMessage, nowFn func() time.Time) error {
	var env ingestEnvelope
	if err := json.Unmarshal([]byte(msg.Body), &env); err != nil {
		return err
	}
	if env.Kind != "mobile-share" {
		return nil
	}
	nowISO := nowFn().UTC().Format(time.RFC3339)
	vis := env.Payload.Visibility
	if vis != "public" {
		vis = "private"
	}

	var meta URLMetadata
	if env.Payload.URL != "" {
		meta = ResolveURLMetadata(ctx, env.Payload.URL, deps.HTTPClient)
	}

	var mediaKeys []string
	if deps.Downloader != nil && len(env.Payload.MediaKeys) > 0 {
		if err := os.MkdirAll(deps.MediaDir, 0o755); err != nil {
			return err
		}
		for _, key := range env.Payload.MediaKeys {
			raw, err := deps.Downloader.DownloadObject(ctx, deps.BackupBucket, key)
			if err != nil {
				return err
			}
			filename := filepath.Base(key)
			mimeType := ""
			if media.IsHEIC(raw, filename, "") {
				if norm, convErr := media.NormalizeImageForWeb(ctx, deps.HEICConverter, raw, filename, ""); convErr == nil {
					raw = norm.Data
					mimeType = norm.MimeType
					filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + norm.Ext
				}
			}
			localPath := filepath.Join(deps.MediaDir, filename)
			if err := os.WriteFile(localPath, raw, 0o644); err != nil {
				return err
			}
			var rnd [6]byte
			_, _ = rand.Read(rnd[:])
			artID := "media-" + hex.EncodeToString(rnd[:])
			assetKey := "asset://" + artID
			title := env.Payload.Title
			if title == "" {
				title = filename
			}
			if _, err := deps.Repo.SaveArtifact(ctx, model.Artifact{
				ID:         artID,
				AssetKey:   assetKey,
				Kind:       "image",
				Title:      title,
				MimeType:   mimeType,
				FilePath:   localPath,
				Visibility: vis,
				CreatedAt:  nowISO,
			}); err != nil {
				return err
			}
			mediaKeys = append(mediaKeys, assetKey)
		}
	}

	title := firstNonEmpty(env.Payload.Title, meta.Title, env.Payload.URL, "Shared Note")
	createdAt := env.Payload.SharedAt
	if createdAt == "" {
		createdAt = nowISO
	}
	ref, err := deps.Repo.UpsertReference(ctx, model.Reference{
		ID:             "ref-" + env.ID,
		URL:            env.Payload.URL,
		Title:          title,
		Description:    meta.Description,
		Notes:          env.Payload.Text,
		ImageURL:       meta.ImageURL,
		MediaAssetKeys: mediaKeys,
		Tags:           env.Payload.Tags,
		Source:         "mobile-share",
		ReadState:      "unread",
		Visibility:     vis,
		CreatedAt:      createdAt,
		UpdatedAt:      nowISO,
	})
	if err != nil {
		return fmt.Errorf("upsert shared reference: %w", err)
	}
	if ref.Visibility == "public" && deps.OnPublicChange != nil {
		deps.OnPublicChange("mobile_share.public")
	}
	if deps.FleetEmitter != nil {
		_ = deps.FleetEmitter.Emit(ctx, publish.FleetEventEnvelope{
			Type:      "bigboi.reference.saved",
			Source:    "plugin:big-boi",
			Subject:   "reference/" + ref.ID,
			Severity:  "info",
			Title:     "Saved reference: " + ref.Title,
			DedupeKey: "ref:" + ref.ID + ":" + ref.UpdatedAt,
			Payload: map[string]any{
				"id":         ref.ID,
				"visibility": ref.Visibility,
				"source":     ref.Source,
			},
		})
	}
	return nil
}
