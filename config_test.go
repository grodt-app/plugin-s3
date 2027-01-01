package main

import (
	"strings"
	"testing"
)

// parseConfig reads every form of bucket URL and region the providers use, and refuses the malformed ones.
func TestParseConfig(t *testing.T) {
	const (
		key    = "AKIDTESTFAKE"
		secret = "secret-test-fake"
	)
	tests := []struct {
		name            string
		bucketURL       string
		accessKeyID     string
		secretAccessKey string
		region          string
		want            config
		wantErr         string // a substring of the error; "" for none
	}{
		{
			name:            "r2",
			bucketURL:       "https://abc123.r2.cloudflarestorage.com/grodt-backups",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://abc123.r2.cloudflarestorage.com",
				Bucket:          "grodt-backups",
				Region:          "auto",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "r2 with a region in its host and a prefix",
			bucketURL:       "https://abc123.eu.r2.cloudflarestorage.com/b/home/",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://abc123.eu.r2.cloudflarestorage.com",
				Bucket:          "b",
				Prefix:          "home/",
				Region:          "auto",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "r2 with repeated slashes",
			bucketURL:       "https://abc123.r2.cloudflarestorage.com/b//x",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "repeated slashes",
		},
		{
			name:            "amazon path style",
			bucketURL:       "https://s3.eu-central-1.amazonaws.com/my-bucket/a/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.eu-central-1.amazonaws.com",
				Bucket:          "my-bucket",
				Prefix:          "a/b/",
				Region:          "eu-central-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "amazon virtual hosted with a region",
			bucketURL:       "https://my-bucket.s3.eu-west-3.amazonaws.com/",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.eu-west-3.amazonaws.com",
				Bucket:          "my-bucket",
				Region:          "eu-west-3",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "amazon virtual hosted without a region",
			bucketURL:       "https://my-bucket.s3.amazonaws.com/backups",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.amazonaws.com",
				Bucket:          "my-bucket",
				Prefix:          "backups/",
				Region:          "us-east-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "backblaze b2",
			bucketURL:       "https://s3.us-west-004.backblazeb2.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.us-west-004.backblazeb2.com",
				Bucket:          "b",
				Region:          "us-west-004",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "hetzner",
			bucketURL:       "https://fsn1.your-objectstorage.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://fsn1.your-objectstorage.com",
				Bucket:          "b",
				Region:          "fsn1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "hetzner, nbg1",
			bucketURL:       "https://nbg1.your-objectstorage.com/b/home/",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://nbg1.your-objectstorage.com",
				Bucket:          "b",
				Prefix:          "home/",
				Region:          "nbg1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "wasabi",
			bucketURL:       "https://s3.eu-central-1.wasabisys.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.eu-central-1.wasabisys.com",
				Bucket:          "b",
				Region:          "eu-central-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "wasabi, global host",
			bucketURL:       "https://s3.wasabisys.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://s3.wasabisys.com",
				Bucket:          "b",
				Region:          "us-east-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "a host with no rule",
			bucketURL:       "https://storage.example.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "https://storage.example.com",
				Bucket:          "b",
				Region:          "us-east-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "a host with no rule and the region setting",
			bucketURL:       "https://fsn1.your-objectstorage.com/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			region:          "fsn1",
			want: config{
				Endpoint:        "https://fsn1.your-objectstorage.com",
				Bucket:          "b",
				Region:          "fsn1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "minio",
			bucketURL:       "http://127.0.0.1:9000/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			want: config{
				Endpoint:        "http://127.0.0.1:9000",
				Bucket:          "b",
				Region:          "us-east-1",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "spaces around every value",
			bucketURL:       "  https://abc.r2.cloudflarestorage.com/b  ",
			accessKeyID:     "  " + key + "  ",
			secretAccessKey: "  " + secret + "  ",
			region:          "  ",
			want: config{
				Endpoint:        "https://abc.r2.cloudflarestorage.com",
				Bucket:          "b",
				Region:          "auto",
				AccessKeyID:     key,
				SecretAccessKey: secret,
			},
		},
		{
			name:            "not http",
			bucketURL:       "ftp://x/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "http:// or https://",
		},
		{
			name:            "no bucket",
			bucketURL:       "https://x",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "names no bucket",
		},
		{
			name:            "an empty path",
			bucketURL:       "https://x/",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "names no bucket",
		},
		{
			name:            "a query",
			bucketURL:       "https://x/b?y=1",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "must not have a query",
		},
		{
			name:            "a user",
			bucketURL:       "https://user@x/b",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         "must not name a user",
		},
		{
			name:            "an empty URL",
			bucketURL:       "",
			accessKeyID:     key,
			secretAccessKey: secret,
			wantErr:         `the setting "Bucket URL (the bucket's S3 API address)" is empty`,
		},
		{
			name:            "an empty access key ID",
			bucketURL:       "https://x/b",
			accessKeyID:     "",
			secretAccessKey: secret,
			wantErr:         `the setting "Access key ID" is empty`,
		},
		{
			name:            "an empty secret access key",
			bucketURL:       "https://x/b",
			accessKeyID:     key,
			secretAccessKey: "",
			wantErr:         `the setting "Secret access key" is empty`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig(tt.bucketURL, tt.accessKeyID, tt.secretAccessKey, tt.region)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("parseConfig(%q, ...) = %+v, want an error containing %q", tt.bucketURL, got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("parseConfig(%q, ...) = %q, want an error containing %q", tt.bucketURL, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseConfig(%q, ...): %v", tt.bucketURL, err)
			}
			if got != tt.want {
				t.Errorf("parseConfig(%q, ...) = %+v, want %+v", tt.bucketURL, got, tt.want)
			}
		})
	}
}
