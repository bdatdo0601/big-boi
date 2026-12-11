package interest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

const (
	unconfiguredTokenMarker = "UNCONFIGURED"
	ssmTokenCacheTTL        = 60 * time.Second
)

// TokenStore manages revocable bearer/query tokens for private Interest feed endpoints.
type TokenStore interface {
	GetTokens(ctx context.Context) ([]string, error)
	RotateToken(ctx context.Context) (string, error)
	Validate(ctx context.Context, presented string) (bool, error)
}

// SSMClientAPI abstracts the AWS SSM Parameter Store calls needed by SSMTokenStore.
type SSMClientAPI interface {
	GetParameter(ctx context.Context, params *ssm.GetParameterInput, optFns ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
	PutParameter(ctx context.Context, params *ssm.PutParameterInput, optFns ...func(*ssm.Options)) (*ssm.PutParameterOutput, error)
}

// SSMTokenStore reads and rotates tokens in AWS SSM Parameter Store, falling back to env tokens.
type SSMTokenStore struct {
	Client        SSMClientAPI
	ParamName     string
	FallbackEnv   string
	CacheTTL      time.Duration
	Now           func() time.Time
	mu            sync.Mutex
	cachedTokens  []string
	cacheExpireAt time.Time
}

// NewSSMTokenStore initializes an SSMTokenStore using the default AWS config for region.
func NewSSMTokenStore(ctx context.Context, region, paramName, fallbackEnv string) (*SSMTokenStore, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return &SSMTokenStore{
		Client:      ssm.NewFromConfig(cfg),
		ParamName:   strings.TrimSpace(paramName),
		FallbackEnv: strings.TrimSpace(fallbackEnv),
		CacheTTL:    ssmTokenCacheTTL,
	}, nil
}

func (s *SSMTokenStore) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// GetTokens returns active configured tokens from SSM or FallbackEnv.
func (s *SSMTokenStore) GetTokens(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	if !s.cacheExpireAt.IsZero() && s.now().Before(s.cacheExpireAt) && len(s.cachedTokens) > 0 {
		out := append([]string{}, s.cachedTokens...)
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()

	var tokens []string
	if s.Client != nil && s.ParamName != "" {
		resp, err := s.Client.GetParameter(ctx, &ssm.GetParameterInput{
			Name:           aws.String(s.ParamName),
			WithDecryption: aws.Bool(true),
		})
		if err != nil {
			var notFound *ssmtypes.ParameterNotFound
			if !errors.As(err, &notFound) {
				if envTokens := parseTokenList(s.FallbackEnv); len(envTokens) > 0 {
					return envTokens, nil
				}
				return nil, fmt.Errorf("ssm get parameter %s: %w", s.ParamName, err)
			}
		} else if resp.Parameter != nil && resp.Parameter.Value != nil {
			tokens = parseTokenList(*resp.Parameter.Value)
		}
	}
	if len(tokens) == 0 {
		tokens = parseTokenList(s.FallbackEnv)
	}

	ttl := s.CacheTTL
	if ttl <= 0 {
		ttl = ssmTokenCacheTTL
	}
	if len(tokens) > 0 {
		s.mu.Lock()
		s.cachedTokens = append([]string{}, tokens...)
		s.cacheExpireAt = s.now().Add(ttl)
		s.mu.Unlock()
	}
	return tokens, nil
}

// RotateToken generates a new cryptographically random token and writes it to SSM Parameter Store.
func (s *SSMTokenStore) RotateToken(ctx context.Context) (string, error) {
	if s.Client == nil || s.ParamName == "" {
		return "", errors.New("SSM token store is not configured")
	}
	tok, err := generateRandomToken()
	if err != nil {
		return "", err
	}
	_, err = s.Client.PutParameter(ctx, &ssm.PutParameterInput{
		Name:      aws.String(s.ParamName),
		Value:     aws.String(tok),
		Type:      ssmtypes.ParameterTypeString,
		Overwrite: aws.Bool(true),
	})
	if err != nil {
		return "", fmt.Errorf("ssm put parameter %s: %w", s.ParamName, err)
	}
	ttl := s.CacheTTL
	if ttl <= 0 {
		ttl = ssmTokenCacheTTL
	}
	s.mu.Lock()
	s.cachedTokens = []string{tok}
	s.cacheExpireAt = s.now().Add(ttl)
	s.mu.Unlock()
	return tok, nil
}

// Validate checks presented against configured tokens using constant-time SHA-256 comparison.
func (s *SSMTokenStore) Validate(ctx context.Context, presented string) (bool, error) {
	if strings.TrimSpace(presented) == "" {
		return false, nil
	}
	tokens, err := s.GetTokens(ctx)
	if err != nil {
		return false, err
	}
	return ConstantTimeMatchesAnyToken(presented, tokens), nil
}

// LocalTokenStore persists the private Interest feed token on disk for --local mode.
type LocalTokenStore struct {
	mu       sync.Mutex
	filePath string
}

// NewLocalTokenStore creates a LocalTokenStore backed by <dataDir>/interest-feed-token.txt.
func NewLocalTokenStore(dataDir string) *LocalTokenStore {
	return &LocalTokenStore{
		filePath: filepath.Join(dataDir, "interest-feed-token.txt"),
	}
}

// GetTokens reads configured tokens from disk.
func (l *LocalTokenStore) GetTokens(_ context.Context) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	raw, err := os.ReadFile(l.filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseTokenList(string(raw)), nil
}

// RotateToken generates a new random token and persists it with 0600 permissions.
func (l *LocalTokenStore) RotateToken(_ context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tok, err := generateRandomToken()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(l.filePath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(l.filePath, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

// Validate checks presented against stored local tokens using constant-time SHA-256 comparison.
func (l *LocalTokenStore) Validate(ctx context.Context, presented string) (bool, error) {
	if strings.TrimSpace(presented) == "" {
		return false, nil
	}
	tokens, err := l.GetTokens(ctx)
	if err != nil {
		return false, err
	}
	return ConstantTimeMatchesAnyToken(presented, tokens), nil
}

// ConstantTimeMatchesAnyToken compares SHA-256 digests of presented against each allowed token.
func ConstantTimeMatchesAnyToken(presented string, allowed []string) bool {
	trimmed := strings.TrimSpace(presented)
	if trimmed == "" || len(allowed) == 0 {
		return false
	}
	presentedSum := sha256.Sum256([]byte(trimmed))
	matched := false
	for _, candidate := range allowed {
		if candidate == "" {
			continue
		}
		candSum := sha256.Sum256([]byte(candidate))
		if subtle.ConstantTimeCompare(presentedSum[:], candSum[:]) == 1 {
			matched = true
		}
	}
	return matched
}

func parseTokenList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == unconfiguredTokenMarker {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok != "" && tok != unconfiguredTokenMarker {
			out = append(out, tok)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func generateRandomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
