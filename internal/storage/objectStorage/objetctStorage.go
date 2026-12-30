package objectstorage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"mime"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type ObjectStorage interface {
	Put(ctx context.Context, fileBytes []byte, objectKey string, mimeType string) (string, error)
	Get(ctx context.Context, objectKey string) ([]byte, error)
	GetPresignedURL(ctx context.Context, objectKey, filename string) (string, error)
	Delete(filename string) (string, error)
}

type R2 struct {
	r2Client        *s3.Client
	r2PresignClient *s3.PresignClient
	bucketName      string
	accessKeyID     string
	secretAccessKey string
	accountID       string
}

// Uploads a given file, with the given filename (string),
func (o *R2) Put(ctx context.Context, fileBytes []byte, objectKey string, mimeType string) (string, error) {
	res, err := o.r2Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(o.bucketName),
		Key:         aws.String(objectKey),
		Body:        bytes.NewReader(fileBytes),
		ContentType: aws.String(mimeType),
	})

	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		return "", fmt.Errorf("error when uploading file: %w", apiErr)
	} else if err != nil {
		return "", err
	}

	return aws.ToString(res.ETag), nil
}

func (o *R2) Get(ctx context.Context, objectKey string) ([]byte, error) {
	res, err := o.r2Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &o.bucketName,
		Key:    &objectKey,
	})

	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		return nil, fmt.Errorf("error when getting object: %w", apiErr)
	} else if err != nil {
		return nil, err
	}

	result, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	return result, nil
}

func (o *R2) GetPresignedURL(ctx context.Context, objectKey, filename string) (string, error) {
	input := &s3.GetObjectInput{
		Bucket: aws.String(o.bucketName),
		Key: aws.String(objectKey),
	}

	// Keep the existing Overleaf import window. PDF links are issued on each click.
	expiry := 2 * time.Hour
	if filename != "" {
		expiry = time.Minute
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
		input.ResponseContentDisposition = aws.String(disposition)
	}

	res, err := o.r2PresignClient.PresignGetObject(ctx, input, func(opts *s3.PresignOptions) {
		opts.Expires = expiry
	})

	if err != nil {
		return "", err
	}

	return res.URL, nil
}

func (o R2) Delete(filename string) (string, error) {
	return "", errors.New("R2 Delete not implemented")
}

func NewR2(ctx context.Context, bucketName, accessKeyID, secretAccessKey, accountID string) (*R2, error) {
	r2Client, err := newR2Client(ctx, accountID, accessKeyID, secretAccessKey, bucketName)
	if err != nil {
		return nil, fmt.Errorf("error when creating r2 client: %w", err)
	}

	r2PresignClient := s3.NewPresignClient(r2Client)

	return &R2{r2Client: r2Client, bucketName: bucketName, accessKeyID: accessKeyID, secretAccessKey: secretAccessKey, accountID: accountID, r2PresignClient: r2PresignClient}, nil
}

func newR2Client(ctx context.Context, accountID, accessKey, secretKey, bucketName string) (*s3.Client, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion("auto"),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		))
	if err != nil {
		return nil, fmt.Errorf("error when creating s3 default config: %w", err)
	}

	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(
			fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID),
		)
	}), nil
}

// Given a user id, and user name, returns a fileName and a unique objectKey
// The filename is formated as: "{userID}_Resume"
func CreateFileMetadata(userID string) (string, string) {
	fileName := fmt.Sprintf("%s.pdf", userID)
	objectKey := fmt.Sprintf("%s_%s", userID, rand.Text())
	return fileName, objectKey
}
