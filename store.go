package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/middleware"

	"github.com/grodt-app/grodt/sdk"
)

// maxUpload is the most one PutObject takes: S3's own limit for a single upload.
const maxUpload = 5 * 1024 * 1024 * 1024

// store is a bucket, and the client that puts backups in it, lists them, gets them back and removes them.
type store struct {
	client   *s3.Client
	bucket   string
	prefix   string
	endpoint string
	take     func() error

	// pageSize is the most objects a list page holds, when above 0; 0 means the server's default. It exists so
	// that a test exercises paging.
	pageSize int32
}

// newStore is a store of the config's bucket. take is called before every request to the storage, retries included;
// an error stops the request.
func newStore(cfg config, take func() error) *store {
	return newStoreWithClient(cfg, take, nil)
}

// newStoreWithClient is newStore with an HTTP client of the caller's, for a test's fake server.
func newStoreWithClient(cfg config, take func() error, httpClient *http.Client) *store {
	s := &store{
		bucket:   cfg.Bucket,
		prefix:   cfg.Prefix,
		endpoint: cfg.Endpoint,
		take:     take,
	}
	o := s3.Options{
		Region:                     cfg.Region,
		BaseEndpoint:               aws.String(cfg.Endpoint),
		UsePathStyle:               true,
		Credentials:                credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if httpClient != nil {
		o.HTTPClient = httpClient
	}
	// Added after the retry middleware, so that every attempt takes a token, not only the first.
	o.APIOptions = append(o.APIOptions, func(stack *middleware.Stack) error {
		return stack.Finalize.Add(middleware.FinalizeMiddlewareFunc("TakeProviderLimit",
			func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
				if err := s.take(); err != nil {
					return middleware.FinalizeOutput{}, middleware.Metadata{}, err
				}
				return next.HandleFinalize(ctx, in)
			}), middleware.After)
	})
	s.client = s3.New(o)
	return s
}

// key is the object key of the backup name: the prefix and the name.
func (s *store) key(name string) string { return s.prefix + name }

// put stores the file at path in the bucket under name, replacing a file of that name.
func (s *store) put(ctx context.Context, name, path string) error {
	key := s.key(name)
	f, err := os.Open(path)
	if err != nil {
		return s.wrapErr("storing", name, key, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s.wrapErr("storing", name, key, err)
	}
	if info.Size() > maxUpload {
		return s.wrapErr("storing", name, key, fmt.Errorf("the file is larger than 5 GiB, the most one upload takes"))
	}
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          f,
		ContentLength: aws.Int64(info.Size()),
	}); err != nil {
		return s.wrapErr("storing", name, key, err)
	}
	return nil
}

// list returns every backup in the bucket under the prefix, an empty slice when there is none. Objects in
// sub-folders are not backups of this destination, and neither are other files: the core keeps only Grodt's names.
func (s *store) list(ctx context.Context) ([]sdk.BackupFile, error) {
	files := []sdk.BackupFile{}
	in := &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(s.prefix),
	}
	if s.pageSize > 0 {
		in.MaxKeys = aws.Int32(s.pageSize)
	}
	pages := s3.NewListObjectsV2Paginator(s.client, in)
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing at %s, bucket %s, prefix %q: %w", s.endpoint, s.bucket, s.prefix, err)
		}
		for _, object := range page.Contents {
			name := strings.TrimPrefix(aws.ToString(object.Key), s.prefix)
			if name == "" || strings.Contains(name, "/") {
				continue
			}
			var size int64
			if object.Size != nil {
				size = *object.Size
			}
			var t time.Time
			if object.LastModified != nil {
				t = *object.LastModified
			}
			files = append(files, sdk.BackupFile{Name: name, Size: size, Time: t})
		}
	}
	return files, nil
}

// get writes the backup name back to path, creating or replacing it there. A half file is never left at path.
func (s *store) get(ctx context.Context, name, path string) error {
	key := s.key(name)
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return s.wrapErr("getting", name, key, err)
	}
	defer out.Body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return s.wrapErr("getting", name, key, err)
	}
	if _, err := io.Copy(f, out.Body); err != nil {
		f.Close()
		os.Remove(path)
		return s.wrapErr("getting", name, key, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return s.wrapErr("getting", name, key, err)
	}
	return nil
}

// remove deletes the backup name from the bucket.
func (s *store) remove(ctx context.Context, name string) error {
	key := s.key(name)
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}); err != nil {
		return s.wrapErr("removing", name, key, err)
	}
	return nil
}

// wrapErr names what the store did, the endpoint, the bucket and the key, and wraps the cause. It never holds the
// credentials, which the AWS SDK's own errors omit too.
func (s *store) wrapErr(doing, name, key string, err error) error {
	return fmt.Errorf("%s %s at %s, bucket %s, key %s: %w", doing, name, s.endpoint, s.bucket, key, err)
}
