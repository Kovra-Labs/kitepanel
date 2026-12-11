package offsite

import (
	"bytes"
	"context"
	"crypto/rand"
	"github.com/kitepanel/kitepanel/internal/offsite/s3fake"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// AWS's published SigV4 examples for S3 (GET object with Range, and list objects).
func TestSignMatchesAWSExamples(t *testing.T) {
	c := New(Config{Endpoint: "s3.amazonaws.com", Region: "us-east-1", Bucket: "examplebucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	c.now = func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }
	empty := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	for _, tc := range []struct {
		key  string
		q    url.Values
		hdr  map[string]string
		want string
	}{
		{"test.txt", nil, map[string]string{"Range": "bytes=0-9"}, "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		{"", url.Values{"max-keys": {"2"}, "prefix": {"J"}}, nil, "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	} {
		u := c.objectURL(tc.key, tc.q)
		req, _ := http.NewRequest("GET", u.String(), nil)
		req.URL = u
		for k, v := range tc.hdr {
			req.Header.Set(k, v)
		}
		c.sign(req, empty)
		if a := req.Header.Get("Authorization"); !strings.HasSuffix(a, "Signature="+tc.want) {
			t.Errorf("%s: %s", tc.key, a)
		}
	}
}

func TestEncryptRoundTripAndTamper(t *testing.T) {
	pass := "correct horse battery"
	for _, n := range []int{0, 10, chunkSize, chunkSize + 1, 3*chunkSize - 7} {
		plain := make([]byte, n)
		rand.Read(plain)
		var enc bytes.Buffer
		if err := Encrypt(&enc, bytes.NewReader(plain), pass); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Decrypt(&out, bytes.NewReader(enc.Bytes()), pass); err != nil || !bytes.Equal(out.Bytes(), plain) {
			t.Fatalf("size %d: round trip failed: %v", n, err)
		}
		if Decrypt(io.Discard, bytes.NewReader(enc.Bytes()), pass+"x") == nil {
			t.Fatalf("size %d: wrong passphrase accepted", n)
		}
		b := enc.Bytes()
		if Decrypt(io.Discard, bytes.NewReader(b[:len(b)-1]), pass) == nil {
			t.Fatalf("size %d: cut file accepted", n)
		}
		if Decrypt(io.Discard, bytes.NewReader(append(bytes.Clone(b), 0)), pass) == nil {
			t.Fatalf("size %d: extended file accepted", n)
		}
		if n > chunkSize {
			// Drop the last chunk: the one before it is not marked last, so this must fail.
			first := 8 + saltLen + 4 + chunkSize + 16
			if Decrypt(io.Discard, bytes.NewReader(b[:first]), pass) == nil {
				t.Fatalf("size %d: truncated at a chunk boundary accepted", n)
			}
		}
	}
	if Encrypt(io.Discard, strings.NewReader("x"), "short") == nil {
		t.Fatal("short passphrase accepted")
	}
}

func TestClientAgainstFakeBucket(t *testing.T) {
	fs := s3fake.New("bkt", "AKIDTEST")
	srv := httptest.NewServer(fs)
	defer srv.Close()
	Scheme, AllowPrivate = "http", true
	defer func() { Scheme, AllowPrivate = "https", false }()
	c := New(Config{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Bucket: "bkt", AccessKey: "AKIDTEST", SecretKey: "secret-secret", PathStyle: true})
	ctx := context.Background()
	dir := t.TempDir()
	write := func(name string, n int) *os.File {
		b := make([]byte, n)
		rand.Read(b)
		os.WriteFile(filepath.Join(dir, name), b, 0o600)
		f, _ := os.Open(filepath.Join(dir, name))
		t.Cleanup(func() { f.Close() })
		return f
	}
	small := write("small", 1000)
	if err := c.Put(ctx, "kp/site/a.test/a.test_20260101-000000.tar.gz", small); err != nil {
		t.Fatal(err)
	}
	big := write("big", multipartAt+5)
	if err := c.Put(ctx, "kp/full/server/server_20260101-000000.tar", big); err != nil {
		t.Fatal(err)
	}
	if len(fs.Uploads) != 1 || len(fs.Uploads["1"]) != 5 {
		t.Fatalf("multipart not used as expected: %d uploads", len(fs.Uploads))
	}
	want, _ := os.ReadFile(filepath.Join(dir, "big"))
	var got bytes.Buffer
	if err := c.Get(ctx, "kp/full/server/server_20260101-000000.tar", &got); err != nil || !bytes.Equal(got.Bytes(), want) {
		t.Fatal("big file differs", err)
	}
	list, err := c.List(ctx, "kp/site/")
	if err != nil || len(list) != 1 || list[0].Size != 1000 || list[0].Modified == 0 {
		t.Fatalf("%v %+v", err, list)
	}
	if err := c.Delete(ctx, list[0].Key); err != nil {
		t.Fatal(err)
	}
	err = c.Get(ctx, list[0].Key, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "NoSuchKey") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("missing object: %v", err)
	}
	bad := New(Config{Endpoint: c.cfg.Endpoint, Bucket: "bkt", AccessKey: "OTHER", SecretKey: "x", PathStyle: true})
	if _, err := bad.List(ctx, ""); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("unsigned request accepted: %v", err)
	}
}

func TestDialGuardRefusesLoopbackAndMetadata(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	Scheme = "http"
	defer func() { Scheme = "https" }()
	c := New(Config{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Bucket: "b", AccessKey: "a", SecretKey: "s", PathStyle: true})
	if _, err := c.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback reached: %v", err)
	}
}
