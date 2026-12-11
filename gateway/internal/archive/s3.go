package archive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var (
	ErrUnavailable   = errors.New("archive: object store unavailable")
	ErrNotFound      = errors.New("archive: object not found")
	ErrInvalidPrefix = errors.New("archive: key must be strictly under logs/ prefix")
)

// ObjectMeta describes a stored object in Garage S3.
type ObjectMeta struct {
	Key  string
	Size int64
	ETag string
}

// ObjectStore abstracts S3-compatible object operations for log archiving and cold reads.
type ObjectStore interface {
	Ready(ctx context.Context) bool
	PutObject(ctx context.Context, key string, body []byte) error
	GetObject(ctx context.Context, key string) ([]byte, error)
	HeadObject(ctx context.Context, key string) (ObjectMeta, error)
	ListObjects(ctx context.Context, prefix string) ([]ObjectMeta, error)
}

// S3Config configures a Garage S3 client with path-style addressing.
type S3Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
}

// S3ConfigFromEnv loads Garage S3 configuration from environment variables.
func S3ConfigFromEnv(get func(string) string) S3Config {
	region := get("ZROUTE_S3_REGION")
	if region == "" {
		region = "garage"
	}
	return S3Config{
		Endpoint:  get("ZROUTE_S3_ENDPOINT"),
		Region:    region,
		Bucket:    get("ZROUTE_S3_BUCKET"),
		AccessKey: get("ZROUTE_S3_ACCESS_KEY"),
		SecretKey: get("ZROUTE_S3_SECRET_KEY"),
	}
}

// ValidateArchiveKey ensures the archive worker only operates under logs/ and never touches recovery/.
func ValidateArchiveKey(key string) error {
	if !strings.HasPrefix(key, "logs/") || strings.Contains(key, "..") || strings.Contains(key, "recovery/") {
		return ErrInvalidPrefix
	}
	return nil
}

// S3Store implements ObjectStore against Garage S3 using aws-sdk-go-v2.
type S3Store struct {
	client *s3.Client
	bucket string
}

// NewS3Store constructs an S3Store configured for Garage S3 (UsePathStyle=true).
func NewS3Store(ctx context.Context, cfg S3Config) (*S3Store, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		return nil, ErrUnavailable
	}
	if cfg.Region == "" {
		cfg.Region = "garage"
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, "")),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.UsePathStyle = true
		o.BaseEndpoint = aws.String(cfg.Endpoint)
	})
	return &S3Store{client: client, bucket: cfg.Bucket}, nil
}

// Client returns the underlying S3 client for shared adapter construction.
func (s *S3Store) Client() *s3.Client { return s.client }

// Bucket returns the configured bucket name.
func (s *S3Store) Bucket() string { return s.bucket }

func (s *S3Store) Ready(ctx context.Context) bool {
	if s == nil || s.client == nil || s.bucket == "" || ctx.Err() != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.client.HeadBucket(rctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)})
	return err == nil
}

func (s *S3Store) PutObject(ctx context.Context, key string, body []byte) error {
	if err := ValidateArchiveKey(key); err != nil {
		return err
	}
	if s == nil || s.client == nil || s.bucket == "" {
		return ErrUnavailable
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(body),
	})
	return err
}

func (s *S3Store) GetObject(ctx context.Context, key string) ([]byte, error) {
	if err := ValidateArchiveKey(key); err != nil {
		return nil, err
	}
	if s == nil || s.client == nil || s.bucket == "" {
		return nil, ErrUnavailable
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

func (s *S3Store) HeadObject(ctx context.Context, key string) (ObjectMeta, error) {
	if err := ValidateArchiveKey(key); err != nil {
		return ObjectMeta{}, err
	}
	if s == nil || s.client == nil || s.bucket == "" {
		return ObjectMeta{}, ErrUnavailable
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return ObjectMeta{}, err
	}
	return ObjectMeta{
		Key:  key,
		Size: aws.ToInt64(out.ContentLength),
		ETag: aws.ToString(out.ETag),
	}, nil
}

func (s *S3Store) ListObjects(ctx context.Context, prefix string) ([]ObjectMeta, error) {
	if err := ValidateArchiveKey(prefix); err != nil {
		return nil, err
	}
	if s == nil || s.client == nil || s.bucket == "" {
		return nil, ErrUnavailable
	}
	var out []ObjectMeta
	p := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(prefix),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			out = append(out, ObjectMeta{
				Key:  aws.ToString(obj.Key),
				Size: aws.ToInt64(obj.Size),
				ETag: aws.ToString(obj.ETag),
			})
		}
	}
	return out, nil
}
