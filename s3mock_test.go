package main

// TestAgainstS3Mock shows the store against Adobe's S3Mock, a real implementation of the S3 API, in Docker: it
// stores backups, lists them across several pages, gets one back byte for byte and removes them all. CI sets
// S3_REQUIRE_DOCKER=1, so there the test fails rather than skips when Docker is unavailable.

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestAgainstS3Mock(t *testing.T) {
	requireDocker := os.Getenv("S3_REQUIRE_DOCKER") == "1"
	if _, err := exec.LookPath("docker"); err != nil {
		if requireDocker {
			t.Fatalf("docker is not available: %v", err)
		}
		t.Skip("docker is not available")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		if requireDocker {
			t.Fatalf("docker info failed: %v", err)
		}
		t.Skip("docker is not available")
	}
	ctx := context.Background()
	if out, err := exec.Command("docker", "pull", "-q", "adobe/s3mock:5.2.3").CombinedOutput(); err != nil {
		t.Fatalf("docker pull: %v\n%s", err, out)
	}
	name := fmt.Sprintf("plugin-s3-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	out, err := exec.Command("docker", "run", "-d", "--rm", "--memory", "512m", "--name", name,
		"-p", "127.0.0.1::9090", "adobe/s3mock:5.2.3").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })

	port, err := waitForS3Mock(ctx, name, 60*time.Second)
	if err != nil {
		logs, _ := exec.Command("docker", "logs", "--tail", "30", name).CombinedOutput()
		t.Fatalf("%v\n%s", err, logs)
	}

	cfg, err := parseConfig("http://127.0.0.1:"+port+"/grodt-test/home/", "test-key", "test-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	take := func() error { calls++; return nil }
	s := newStore(cfg, take)
	s.pageSize = 2
	if _, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("grodt-test")}); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	big := make([]byte, 1<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	const bigName = "grodt-backup-20261125T033000Z.tar.gz.age"
	bigPath := filepath.Join(dir, bigName)
	if err := os.WriteFile(bigPath, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.put(ctx, bigName, bigPath); err != nil {
		t.Fatal(err)
	}
	names := []string{bigName}
	for _, day := range []string{"2", "3", "4"} {
		name := "grodt-backup-2026112" + day + "T033000Z.tar.gz.age"
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("backup "+day), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.put(ctx, name, path); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	for _, key := range []string{"home/sub/other", "elsewhere/x"} {
		if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String("grodt-test"),
			Key:    aws.String(key),
			Body:   bytes.NewReader([]byte("other")),
		}); err != nil {
			t.Fatal(err)
		}
	}

	files, err := s.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(names) {
		t.Errorf("listed %d backups, want %d: %v", len(files), len(names), files)
	}
	want := map[string]bool{}
	for _, name := range names {
		want[name] = true
	}
	for _, file := range files {
		if !want[file.Name] {
			t.Errorf("listed an unexpected backup %q", file.Name)
			continue
		}
		delete(want, file.Name)
		if file.Name == bigName {
			if file.Size != int64(len(big)) {
				t.Errorf("the 1 MiB backup has size %d, want %d", file.Size, len(big))
			}
			if file.Time.IsZero() {
				t.Error("the 1 MiB backup has no time")
			}
		}
	}
	for name := range want {
		t.Errorf("did not list the backup %q", name)
	}

	gotPath := filepath.Join(dir, "got")
	if err := s.get(ctx, bigName, gotPath); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, big) {
		t.Error("the backup read back differs from the file stored")
	}

	for _, name := range names {
		if err := s.remove(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	files, err = s.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Errorf("listed %d backups after removing all, want none: %v", len(files), files)
	}
	if calls == 0 {
		t.Error("no request took a token")
	}
}

// waitForS3Mock waits for the container's port and for an HTTP answer on it, and returns the port.
func waitForS3Mock(ctx context.Context, name string, timeout time.Duration) (string, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		out, err := exec.Command("docker", "port", name, "9090/tcp").Output()
		if err != nil {
			lastErr = err
		} else if _, port, ok := strings.Cut(strings.TrimSpace(string(out)), ":"); !ok {
			lastErr = fmt.Errorf("docker port printed %q", out)
		} else if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err != nil {
			lastErr = err
		} else {
			conn.Close()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/", nil)
			if err != nil {
				return "", err
			}
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
				return port, nil
			}
			lastErr = err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return "", fmt.Errorf("S3Mock did not answer within %s: %v", timeout, lastErr)
}
