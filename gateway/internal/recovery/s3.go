package recovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// S3Artifacts implements ArtifactStore against Garage S3 strictly under the recovery/ prefix.
type S3Artifacts struct {
	Client *s3.Client
	Bucket string
}

// NewS3Artifacts constructs a Garage S3-backed ArtifactStore with path-style addressing.
func NewS3Artifacts(ctx context.Context, endpoint, region, bucket, accessKey, secretKey string) (*S3Artifacts, error) {
	if endpoint == "" || bucket == "" {
		return nil, ErrUnavailable
	}
	if region == "" {
		region = "garage"
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.UsePathStyle = true
		o.BaseEndpoint = aws.String(endpoint)
	})
	return &S3Artifacts{Client: client, Bucket: bucket}, nil
}

func recoveryObjectKey(key string) (string, error) {
	if key == "" || strings.Contains(key, "..") || strings.HasPrefix(key, "logs/") || strings.ContainsRune(key, 0) {
		return "", ErrInvalid
	}
	trimmed := strings.TrimPrefix(key, "/")
	if strings.HasPrefix(trimmed, "recovery/") {
		return trimmed, nil
	}
	return "recovery/" + trimmed, nil
}

func (s *S3Artifacts) Ready(ctx context.Context) bool {
	if s == nil || s.Client == nil || s.Bucket == "" || ctx.Err() != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Client.HeadBucket(rctx, &s3.HeadBucketInput{Bucket: aws.String(s.Bucket)})
	return err == nil
}

func (s *S3Artifacts) Put(ctx context.Context, key string, data []byte, expiresAt time.Time) error {
	if !s.Ready(ctx) {
		return ErrUnavailable
	}
	objKey, err := recoveryObjectKey(key)
	if err != nil {
		return err
	}
	payload := append([]byte(nil), data...)
	_, err = s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(objKey),
		Body:   bytes.NewReader(payload),
		Metadata: map[string]string{
			"expires-at": expiresAt.UTC().Format(time.RFC3339Nano),
		},
	})
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *S3Artifacts) Get(ctx context.Context, key string) ([]byte, error) {
	if !s.Ready(ctx) {
		return nil, ErrUnavailable
	}
	objKey, err := recoveryObjectKey(key)
	if err != nil {
		return nil, err
	}
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(objKey),
	})
	if err != nil {
		var noKey *types.NoSuchKey
		if errors.As(err, &noKey) {
			return nil, ErrNotFound
		}
		var respErr *smithyhttp.ResponseError
		if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, ErrUnavailable
	}
	return append([]byte(nil), b...), nil
}
