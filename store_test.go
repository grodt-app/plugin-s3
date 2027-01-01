package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testBucket      = "grodt-backups"
	testAccessKeyID = "AKIDTESTFAKE"
	testSecret      = "secret-test-fake"
	s3Namespace     = "http://s3.amazonaws.com/doc/2006-03-01/"
)

// fakeS3 is an S3 server enough for the store: objects in a map, path-style, and paging of two keys a page.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string]fakeObject
	requests []fakeRequest
	status   int // when not 0, every request answers this status with an S3 XML error
}

type fakeObject struct {
	data []byte
	time time.Time
}

type fakeRequest struct {
	method string
	path   string
	query  string
	host   string
	header http.Header
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	t.Helper()
	f := &fakeS3{objects: map[string]fakeObject{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, fakeRequest{
		method: r.Method,
		path:   r.URL.Path,
		query:  r.URL.RawQuery,
		host:   r.Host,
		header: r.Header.Clone(),
	})
	status := f.status
	f.mu.Unlock()
	if status != 0 {
		writeS3Error(w, status)
		return
	}
	_, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch r.Method {
	case http.MethodPut:
		f.store(key, body)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		if r.URL.Query().Get("list-type") == "2" {
			f.list(w, r.URL.Query())
			return
		}
		f.mu.Lock()
		object, ok := f.objects[key]
		f.mu.Unlock()
		if !ok {
			writeS3Error(w, http.StatusNotFound)
			return
		}
		w.Write(object.data)
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.objects, key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeS3Error(w, http.StatusMethodNotAllowed)
	}
}

// list answers one page of the objects under the prefix, at most two, with a token when another page follows.
func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
	prefix := q.Get("prefix")
	start := q.Get("continuation-token")
	f.mu.Lock()
	keys := make([]string, 0, len(f.objects))
	for key := range f.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	objects := make(map[string]fakeObject, len(f.objects))
	for key, object := range f.objects {
		objects[key] = object
	}
	f.mu.Unlock()
	sort.Strings(keys)
	from := 0
	if start != "" {
		for i, key := range keys {
			if key == start {
				from = i
				break
			}
		}
	}
	end := min(from+2, len(keys))
	result := listResult{XMLNS: s3Namespace, IsTruncated: end < len(keys)}
	for _, key := range keys[from:end] {
		object := objects[key]
		result.Contents = append(result.Contents, listContent{
			Key:          key,
			Size:         int64(len(object.data)),
			LastModified: object.time.UTC().Format(time.RFC3339),
		})
	}
	if result.IsTruncated {
		result.NextContinuationToken = keys[end]
	}
	w.Header().Set("Content-Type", "application/xml")
	xml.NewEncoder(w).Encode(result)
}

type listResult struct {
	XMLName               xml.Name      `xml:"ListBucketResult"`
	XMLNS                 string        `xml:"xmlns,attr"`
	IsTruncated           bool          `xml:"IsTruncated"`
	NextContinuationToken string        `xml:"NextContinuationToken,omitempty"`
	Contents              []listContent `xml:"Contents"`
}

type listContent struct {
	Key          string `xml:"Key"`
	Size         int64  `xml:"Size"`
	LastModified string `xml:"LastModified"`
}

// writeS3Error answers status with the XML body of an S3 error.
func writeS3Error(w http.ResponseWriter, status int) {
	code := map[int]string{
		http.StatusForbidden:           "AccessDenied",
		http.StatusNotFound:            "NoSuchKey",
		http.StatusMethodNotAllowed:    "MethodNotAllowed",
		http.StatusInternalServerError: "InternalError",
	}[status]
	if code == "" {
		code = "Error"
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

// store puts an object directly in the fake, as another writer would.
func (f *fakeS3) store(key string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = fakeObject{data: data, time: time.Now()}
}

func (f *fakeS3) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objects[key]
	return ok
}

func (f *fakeS3) failWith(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

func (f *fakeS3) recorded() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

// testConfig is a config of the fake server, its bucket and the fake credentials.
func testConfig(srv *httptest.Server) config {
	return config{
		Endpoint:        srv.URL,
		Bucket:          testBucket,
		Region:          "us-east-1",
		AccessKeyID:     testAccessKeyID,
		SecretAccessKey: testSecret,
	}
}

// writeBackup writes data to a file in dir and returns its path.
func writeBackup(t *testing.T, dir string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, "grodt-backup-20261125T033000Z.tar.gz.age")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const backupName = "grodt-backup-20261125T033000Z.tar.gz.age"

// The store puts a backup, lists it, gets it back byte for byte and removes it, and the list is then empty.
func TestStoreRoundTrip(t *testing.T) {
	_, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	ctx := context.Background()
	dir := t.TempDir()
	want := []byte("the backup's bytes")
	src := writeBackup(t, dir, want)

	if err := s.put(ctx, backupName, src); err != nil {
		t.Fatalf("put: %v", err)
	}
	files, err := s.list(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("list returned %d files, want 1: %+v", len(files), files)
	}
	got := files[0]
	if got.Name != backupName || got.Size != int64(len(want)) || got.Time.IsZero() {
		t.Errorf("list returned %+v, want the name %s, its size %d and its time", got, backupName, len(want))
	}

	dst := filepath.Join(dir, "back")
	if err := s.get(ctx, backupName, dst); err != nil {
		t.Fatalf("get: %v", err)
	}
	back, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, want) {
		t.Errorf("get wrote %q, want %q", back, want)
	}

	if err := s.remove(ctx, backupName); err != nil {
		t.Fatalf("remove: %v", err)
	}
	files, err = s.list(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if files == nil {
		t.Error("list returned nil, want an empty slice")
	}
	if len(files) != 0 {
		t.Errorf("list after remove returned %+v, want none", files)
	}
}

// With a prefix the store keeps backups under it, and lists plain names: objects in sub-folders and outside the
// prefix are not this destination's backups.
func TestStorePrefix(t *testing.T) {
	f, srv := newFakeS3(t)
	cfg := testConfig(srv)
	cfg.Prefix = "home/"
	s := newStoreWithClient(cfg, func() error { return nil }, srv.Client())
	ctx := context.Background()
	src := writeBackup(t, t.TempDir(), []byte("backup"))

	if err := s.put(ctx, backupName, src); err != nil {
		t.Fatalf("put: %v", err)
	}
	if !f.has("home/" + backupName) {
		t.Errorf("the store did not put the object %q", "home/"+backupName)
	}
	f.store("home/sub/x", []byte("x"))
	f.store("other/y", []byte("y"))

	files, err := s.list(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(files) != 1 || files[0].Name != backupName {
		t.Errorf("list returned %+v, want the name %s alone", files, backupName)
	}
}

// Five objects come back as five names over three pages of two.
func TestStoreListPages(t *testing.T) {
	f, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	ctx := context.Background()
	var want []string
	for i := range 5 {
		name := fmt.Sprintf("grodt-backup-%d.tar.gz.age", i)
		want = append(want, name)
		f.store(name, []byte(name))
	}

	files, err := s.list(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var got []string
	for _, file := range files {
		got = append(got, file.Name)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("list returned %v, want %v", got, want)
	}
	var pages int
	for _, r := range f.recorded() {
		if r.method == http.MethodGet && r.query != "" {
			pages++
		}
	}
	if pages != 3 {
		t.Errorf("the fake answered %d list pages, want 3", pages)
	}
}

// Every request is path-style, to the fake's host, and signed.
func TestStoreRequestsArePathStyle(t *testing.T) {
	f, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	ctx := context.Background()
	src := writeBackup(t, t.TempDir(), []byte("backup"))
	if err := s.put(ctx, backupName, src); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := s.list(ctx); err != nil {
		t.Fatalf("list: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "back")
	if err := s.get(ctx, backupName, dst); err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := s.remove(ctx, backupName); err != nil {
		t.Fatalf("remove: %v", err)
	}

	host := strings.TrimPrefix(srv.URL, "http://")
	requests := f.recorded()
	if len(requests) == 0 {
		t.Fatal("the fake got no requests")
	}
	for _, r := range requests {
		if r.path != "/"+testBucket && !strings.HasPrefix(r.path, "/"+testBucket+"/") {
			t.Errorf("%s %s is not path-style: want a path under /%s", r.method, r.path, testBucket)
		}
		if r.host != host {
			t.Errorf("%s went to the host %s, want %s", r.path, r.host, host)
		}
		if r.header.Get("Authorization") == "" {
			t.Errorf("%s %s has no Authorization header", r.method, r.path)
		}
	}
}

// A put sends no checksum: R2 and others refuse the ones newer clients send by default.
func TestStorePutSendsNoChecksum(t *testing.T) {
	f, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	src := writeBackup(t, t.TempDir(), []byte("backup"))
	if err := s.put(context.Background(), backupName, src); err != nil {
		t.Fatalf("put: %v", err)
	}
	puts := 0
	for _, r := range f.recorded() {
		if r.method != http.MethodPut {
			continue
		}
		puts++
		for name := range r.header {
			lower := strings.ToLower(name)
			if strings.HasPrefix(lower, "x-amz-checksum-") || lower == "x-amz-sdk-checksum-algorithm" {
				t.Errorf("the put sent the header %s", name)
			}
		}
	}
	if puts != 1 {
		t.Errorf("the fake got %d puts, want 1", puts)
	}
}

// take is called once per request, retries included: a put, three list pages, a get and a remove take six.
func TestStoreTakesATokenPerRequest(t *testing.T) {
	f, srv := newFakeS3(t)
	var mu sync.Mutex
	calls := 0
	take := func() error {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil
	}
	s := newStoreWithClient(testConfig(srv), take, srv.Client())
	ctx := context.Background()
	for i := range 5 {
		f.store(fmt.Sprintf("grodt-backup-%d.tar.gz.age", i), []byte("x"))
	}
	src := writeBackup(t, t.TempDir(), []byte("backup"))
	if err := s.put(ctx, backupName, src); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := s.list(ctx); err != nil {
		t.Fatalf("list: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "back")
	if err := s.get(ctx, backupName, dst); err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := s.remove(ctx, backupName); err != nil {
		t.Fatalf("remove: %v", err)
	}

	requests := len(f.recorded())
	mu.Lock()
	got := calls
	mu.Unlock()
	if requests != 6 {
		t.Fatalf("the fake got %d requests, want 6", requests)
	}
	if got != requests {
		t.Errorf("take was called %d times for %d requests", got, requests)
	}
}

// A take that fails stops the request before it is sent.
func TestStoreStopsWhenTakeFails(t *testing.T) {
	f, srv := newFakeS3(t)
	errTake := errors.New("the plugin's limit of requests to the storage is reached")
	s := newStoreWithClient(testConfig(srv), func() error { return errTake }, srv.Client())
	src := writeBackup(t, t.TempDir(), []byte("backup"))

	err := s.put(context.Background(), backupName, src)
	if err == nil {
		t.Fatal("put succeeded, want the take's error")
	}
	if !strings.Contains(err.Error(), errTake.Error()) {
		t.Errorf("put returned %q, want it to contain %q", err, errTake)
	}
	if requests := f.recorded(); len(requests) != 0 {
		t.Errorf("the fake got %d requests, want none", len(requests))
	}
}

// A refused or failed request names the endpoint and the bucket, and never the credentials.
func TestStoreErrorsNameTheEndpointAndBucket(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f, srv := newFakeS3(t)
			f.failWith(status)
			s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
			src := writeBackup(t, t.TempDir(), []byte("backup"))

			err := s.put(context.Background(), backupName, src)
			if err == nil {
				t.Fatalf("put succeeded, want the answer %d", status)
			}
			for _, want := range []string{srv.URL, testBucket} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q does not name %q", err, want)
				}
			}
			for _, secret := range []string{testAccessKeyID, testSecret} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error %q holds the credential %q", err, secret)
				}
			}
		})
	}
}

// Getting a name the bucket does not hold is an error, and leaves no file at the path.
func TestStoreGetMissingLeavesNoFile(t *testing.T) {
	_, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	path := filepath.Join(t.TempDir(), "missing")

	if err := s.get(context.Background(), "grodt-backup-missing.tar.gz.age", path); err == nil {
		t.Fatal("get succeeded, want an error")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("os.Stat(%q) = %v, want the file not to exist", path, err)
	}
}

// A file over 5 GiB is refused before a request. The file is sparse, so the test uses no disk.
func TestStoreRefusesAnUploadOverFiveGiB(t *testing.T) {
	f, srv := newFakeS3(t)
	s := newStoreWithClient(testConfig(srv), func() error { return nil }, srv.Client())
	path := filepath.Join(t.TempDir(), "big")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err := os.Truncate(path, maxUpload+1); err != nil {
		t.Fatal(err)
	}

	err = s.put(context.Background(), backupName, path)
	if err == nil {
		t.Fatal("put succeeded, want the file to be refused")
	}
	if !strings.Contains(err.Error(), "larger than 5 GiB") {
		t.Errorf("put returned %q, want it to say the file is larger than 5 GiB", err)
	}
	if requests := f.recorded(); len(requests) != 0 {
		t.Errorf("the fake got %d requests, want none", len(requests))
	}
}
