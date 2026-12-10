package main

import (
	"context"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/publish"
)

type stubS3Sync struct{}

func (stubS3Sync) SyncDirectory(_ context.Context, _, _ string) (publish.SiteSyncResult, error) {
	return publish.SiteSyncResult{}, nil
}

func TestShouldScheduleStartupPublish(t *testing.T) {
	s3 := stubS3Sync{}

	cases := []struct {
		name                 string
		local                bool
		awsDisabled          bool
		autoPublishEnabled   bool
		autoPublishOnStartup bool
		s3Sync               publish.S3SyncClient
		want                 bool
	}{
		{
			name:                 "production enabled",
			local:                false,
			awsDisabled:          false,
			autoPublishEnabled:   true,
			autoPublishOnStartup: true,
			s3Sync:               s3,
			want:                 true,
		},
		{
			name:                 "local mode skips startup publish",
			local:                true,
			awsDisabled:          false,
			autoPublishEnabled:   true,
			autoPublishOnStartup: true,
			s3Sync:               s3,
			want:                 false,
		},
		{
			name:                 "aws disabled skips startup publish",
			local:                false,
			awsDisabled:          true,
			autoPublishEnabled:   true,
			autoPublishOnStartup: true,
			s3Sync:               s3,
			want:                 false,
		},
		{
			name:                 "auto publish disabled skips startup publish",
			local:                false,
			awsDisabled:          false,
			autoPublishEnabled:   false,
			autoPublishOnStartup: true,
			s3Sync:               s3,
			want:                 false,
		},
		{
			name:                 "startup flag disabled skips startup publish",
			local:                false,
			awsDisabled:          false,
			autoPublishEnabled:   true,
			autoPublishOnStartup: false,
			s3Sync:               s3,
			want:                 false,
		},
		{
			name:                 "nil s3 client skips startup publish",
			local:                false,
			awsDisabled:          false,
			autoPublishEnabled:   true,
			autoPublishOnStartup: true,
			s3Sync:               nil,
			want:                 false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldScheduleStartupPublish(tc.local, tc.awsDisabled, tc.autoPublishEnabled, tc.autoPublishOnStartup, tc.s3Sync); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
