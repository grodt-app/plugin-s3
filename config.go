package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// config is what a call's settings name: the S3-compatible bucket the store sends its requests to.
type config struct {
	Endpoint        string // scheme://host[:port], no path, such as https://abc.r2.cloudflarestorage.com
	Bucket          string
	Prefix          string // "" or a folder ending in "/", such as "home/"
	Region          string
	AccessKeyID     string
	SecretAccessKey string
}

// The settings' labels, as manifest.json shows them to the admin.
const (
	bucketURLSetting       = "Bucket URL (the bucket's S3 API address)"
	accessKeyIDSetting     = "Access key ID"
	secretAccessKeySetting = "Secret access key"
)

var (
	// amazonVirtualHosted is Amazon's virtual-hosted form with a region, such as my-bucket.s3.eu-west-3.amazonaws.com.
	amazonVirtualHosted = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*)\.s3[.-]([a-z0-9-]+)\.amazonaws\.com$`)
	// amazonVirtualHostedGlobal is Amazon's virtual-hosted form without one, such as my-bucket.s3.amazonaws.com.
	amazonVirtualHostedGlobal = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*)\.s3\.amazonaws\.com$`)

	// The endpoint hosts a region is inferred from.
	r2Host        = regexp.MustCompile(`\.r2\.cloudflarestorage\.com$`)
	awsHost       = regexp.MustCompile(`^s3[.-]([a-z0-9-]+)\.amazonaws\.com$`)
	backblazeHost = regexp.MustCompile(`^s3\.([a-z0-9-]+)\.backblazeb2\.com$`)

	// hetznerHost is Hetzner's location form, such as fsn1.your-objectstorage.com.
	hetznerHost = regexp.MustCompile(`^([a-z0-9-]+)\.your-objectstorage\.com$`)
	// wasabiHost is Wasabi's regional form, such as s3.eu-central-1.wasabisys.com.
	wasabiHost = regexp.MustCompile(`^s3\.([a-z0-9-]+)\.wasabisys\.com$`)
)

// parseConfig parses the settings into a config, or says what is wrong with them. It reads nothing but its arguments.
func parseConfig(bucketURL, accessKeyID, secretAccessKey, region string) (config, error) {
	cfg := config{
		AccessKeyID:     strings.TrimSpace(accessKeyID),
		SecretAccessKey: strings.TrimSpace(secretAccessKey),
	}
	bucketURL = strings.TrimSpace(bucketURL)
	switch {
	case bucketURL == "":
		return config{}, fmt.Errorf("the setting %q is empty", bucketURLSetting)
	case cfg.AccessKeyID == "":
		return config{}, fmt.Errorf("the setting %q is empty", accessKeyIDSetting)
	case cfg.SecretAccessKey == "":
		return config{}, fmt.Errorf("the setting %q is empty", secretAccessKeySetting)
	}

	u, err := url.Parse(bucketURL)
	if err != nil {
		return config{}, fmt.Errorf("the bucket URL %q is not a URL: use https://<host>/<bucket>: %w", bucketURL, err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return config{}, fmt.Errorf("the bucket URL must start with http:// or https://, not %q: use https://<host>/<bucket>", u.Scheme)
	case u.Host == "":
		return config{}, fmt.Errorf("the bucket URL names no host: use https://<host>/<bucket>")
	case u.User != nil:
		return config{}, fmt.Errorf("the bucket URL must not name a user: use https://<host>/<bucket>")
	case u.RawQuery != "":
		return config{}, fmt.Errorf("the bucket URL must not have a query: use https://<host>/<bucket>")
	case u.Fragment != "":
		return config{}, fmt.Errorf("the bucket URL must not have a fragment: use https://<host>/<bucket>")
	}

	host := u.Hostname()
	switch {
	case amazonVirtualHosted.MatchString(host):
		m := amazonVirtualHosted.FindStringSubmatch(host)
		cfg.Bucket = m[1]
		cfg.Endpoint = u.Scheme + "://s3." + m[2] + ".amazonaws.com"
		if cfg.Prefix, err = pathPrefix(u.Path); err != nil {
			return config{}, err
		}
	case amazonVirtualHostedGlobal.MatchString(host):
		m := amazonVirtualHostedGlobal.FindStringSubmatch(host)
		cfg.Bucket = m[1]
		cfg.Endpoint = u.Scheme + "://s3.amazonaws.com"
		if cfg.Prefix, err = pathPrefix(u.Path); err != nil {
			return config{}, err
		}
	default:
		path := strings.Trim(u.Path, "/")
		if strings.Contains(path, "//") {
			return config{}, fmt.Errorf("the bucket URL has repeated slashes in its path: use https://<host>/<bucket>")
		}
		if path == "" {
			return config{}, fmt.Errorf("the bucket URL names no bucket: use https://<host>/<bucket>")
		}
		bucket, rest, _ := strings.Cut(path, "/")
		cfg.Bucket = bucket
		if rest != "" {
			cfg.Prefix = rest + "/"
		}
		cfg.Endpoint = u.Scheme + "://" + u.Host
	}

	if region = strings.TrimSpace(region); region != "" {
		cfg.Region = region
	} else {
		cfg.Region = inferRegion(cfg.Endpoint)
	}
	return cfg, nil
}

// pathPrefix is p, the path of a virtual-hosted bucket URL, as a store prefix: "" or a folder ending in exactly one "/".
func pathPrefix(p string) (string, error) {
	p = strings.Trim(p, "/")
	if strings.Contains(p, "//") {
		return "", fmt.Errorf("the bucket URL has repeated slashes in its path: use https://<host>/<bucket>")
	}
	if p == "" {
		return "", nil
	}
	return p + "/", nil
}

// inferRegion is the region the endpoint's host names, or us-east-1 when it names none.
func inferRegion(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "us-east-1"
	}
	host := u.Hostname()
	switch {
	case r2Host.MatchString(host):
		return "auto"
	case awsHost.MatchString(host):
		return awsHost.FindStringSubmatch(host)[1]
	case host == "s3.amazonaws.com":
		return "us-east-1"
	case backblazeHost.MatchString(host):
		return backblazeHost.FindStringSubmatch(host)[1]
	case hetznerHost.MatchString(host):
		return hetznerHost.FindStringSubmatch(host)[1]
	case wasabiHost.MatchString(host):
		return wasabiHost.FindStringSubmatch(host)[1]
	}
	return "us-east-1"
}
