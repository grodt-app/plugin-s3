// Command plugin-s3 is the Grodt plugin S3-compatible storage: it stores Grodt's backups in an S3-compatible bucket:
// Cloudflare R2, Amazon S3, Backblaze B2, Hetzner, Wasabi, MinIO and others.
package main

import (
	"fmt"

	"github.com/grodt-app/grodt/sdk"
)

func main() {
	sdk.Serve(register)
}

// register registers the plugin's handlers, which main serves and a test checks against the manifest.
func register(p *sdk.Plugin) {
	p.BackupDestination("bucket", sdk.BackupDestination{Put: put, List: list, Get: get, Delete: remove})
}

// connectionSettings are the four values a call's store is built from.
type connectionSettings struct {
	BucketURL       string
	AccessKeyID     string
	SecretAccessKey string
	Region          string
}

// connectionFor picks the source of a call's connection: the location's values when the call carries any,
// otherwise the plugin's settings, which get reads. It reads no plugin setting when the call carries location values,
// so one location's bucket never mixes with another's; a key the location leaves out is "".
func connectionFor(location map[string]string, get func(key string) (string, error)) (connectionSettings, error) {
	if len(location) > 0 {
		return connectionSettings{
			BucketURL:       location["bucketUrl"],
			AccessKeyID:     location["accessKeyId"],
			SecretAccessKey: location["secretAccessKey"],
			Region:          location["region"],
		}, nil
	}
	var conn connectionSettings
	var err error
	if conn.BucketURL, err = get("bucketUrl"); err != nil {
		return connectionSettings{}, err
	}
	if conn.AccessKeyID, err = get("accessKeyId"); err != nil {
		return connectionSettings{}, err
	}
	if conn.SecretAccessKey, err = get("secretAccessKey"); err != nil {
		return connectionSettings{}, err
	}
	if conn.Region, err = get("region"); err != nil {
		return connectionSettings{}, err
	}
	return conn, nil
}

// storeFor builds the store of the call's connection, which it reads again on every call: the settings can change
// meanwhile. The store takes one of the plugin's limit's tokens before every request to the storage.
func storeFor(c *sdk.Call) (*store, error) {
	conn, err := connectionFor(c.Location(), func(key string) (string, error) {
		return c.Settings().Get(key)
	})
	if err != nil {
		return nil, err
	}
	cfg, err := parseConfig(conn.BucketURL, conn.AccessKeyID, conn.SecretAccessKey, conn.Region)
	if err != nil {
		return nil, err
	}
	return newStore(cfg, func() error {
		ok, retryAt, err := c.Limit("s3").Take()
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the plugin's limit of requests to the storage is reached until %s UTC; the backup is tried again later", retryAt.UTC().Format("15:04"))
		}
		return nil
	}), nil
}

// put stores the backup at path in the bucket under name.
func put(c *sdk.Call, name, path string) error {
	s, err := storeFor(c)
	if err != nil {
		return err
	}
	return s.put(c, name, path)
}

// list returns every backup the bucket holds.
func list(c *sdk.Call) ([]sdk.BackupFile, error) {
	s, err := storeFor(c)
	if err != nil {
		return nil, err
	}
	return s.list(c)
}

// get writes the backup name back to path.
func get(c *sdk.Call, name, path string) error {
	s, err := storeFor(c)
	if err != nil {
		return err
	}
	return s.get(c, name, path)
}

// remove deletes the backup name from the bucket.
func remove(c *sdk.Call, name string) error {
	s, err := storeFor(c)
	if err != nil {
		return err
	}
	return s.remove(c, name)
}
