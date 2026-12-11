package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/offsite"
	"github.com/kitepanel/kitepanel/internal/offsite/s3fake"
	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestOffsiteUploadPruneAndFetch(t *testing.T) {
	bucket := s3fake.New("kp-backups", "AKIDAGENT")
	srv := httptest.NewServer(bucket)
	defer srv.Close()
	offsite.Scheme, offsite.AllowPrivate = "http", true
	defer func() { offsite.Scheme, offsite.AllowPrivate = "https", false }()
	root := t.TempDir()
	backupRoot = root
	defer func() { backupRoot = spec.BackupRoot }()

	r := &spec.RemoteStore{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Region: "auto", Bucket: "kp-backups", Prefix: "srv1",
		AccessKey: "AKIDAGENT", SecretKey: "secret-key-123", PathStyle: true, Passphrase: "long enough passphrase", Keep: 2}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	var log []string
	e := &Executor{Log: func(s string) { log = append(log, s) }}
	dir := filepath.Join(root, "site", "a.test")
	os.MkdirAll(dir, 0o700)
	files := []string{"a.test_20260101-000000.tar.gz", "a.test_20260102-000000.tar.gz", "a.test_20260103-000000.tar.gz"}
	for i, f := range files {
		os.WriteFile(filepath.Join(dir, f), bytes.Repeat([]byte{byte('a' + i)}, 3<<20), 0o600)
		if err := e.uploadOffsite(context.Background(), r, "site", "a.test", filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	if len(bucket.Objs) != 2 {
		t.Fatalf("keep 2: %d objects", len(bucket.Objs))
	}
	if _, ok := bucket.Objs["srv1/site/a.test/"+files[0]+offsite.EncryptedExt]; ok {
		t.Fatal("the oldest copy was not pruned")
	}
	stored := bucket.Objs["srv1/site/a.test/"+files[2]+offsite.EncryptedExt]
	if len(stored) == 0 || bytes.Contains(stored, bytes.Repeat([]byte{'c'}, 64)) {
		t.Fatal("the bucket holds the backup unencrypted")
	}
	if strings.Contains(strings.Join(log, "\n"), r.SecretKey) || strings.Contains(strings.Join(log, "\n"), r.Passphrase) {
		t.Fatal("a secret reached the job log")
	}

	// Lost locally: fetch it back.
	os.Remove(filepath.Join(dir, files[2]))
	f := spec.OffsiteFetch{Remote: r, Kind: "site", Name: "a.test", File: files[2]}
	if _, err := e.OffsiteFetch(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, files[2]))
	if !bytes.Equal(got, bytes.Repeat([]byte{'c'}, 3<<20)) {
		t.Fatal("fetched backup differs")
	}
	if _, err := e.OffsiteFetch(context.Background(), f); err == nil {
		t.Fatal("an existing local backup was overwritten")
	}
	os.Remove(filepath.Join(dir, files[2]))
	wrong := *r
	wrong.Passphrase = "another long passphrase"
	if _, err := e.OffsiteFetch(context.Background(), spec.OffsiteFetch{Remote: &wrong, Kind: "site", Name: "a.test", File: files[2]}); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, files[2])); err == nil {
		t.Fatal("a failed fetch left a file behind")
	}

	// The RPC list shows what can be fetched.
	rpc := &RPC{}
	list, err := rpc.offsiteList(context.Background(), req(t, map[string]any{"endpoint": r.Endpoint, "region": "auto", "bucket": r.Bucket,
		"prefix": r.Prefix, "access_key": r.AccessKey, "secret_key": r.SecretKey, "path_style": true}))
	if err != nil || !strings.Contains(strings.ReplaceAll(toJSON(list), " ", ""), `"encrypted":true`) {
		t.Fatalf("%v %s", err, toJSON(list))
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestReadPublicKeyRefusesLinksAndOtherFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(dir+"/secret", []byte("root:$6$hash:19000:0:99999:7:::\n"), 0o600)
	os.Symlink(dir+"/secret", dir+"/link.pub")
	if _, err := readPublicKey(dir + "/link.pub"); err == nil {
		t.Fatal("followed a link")
	}
	if _, err := readPublicKey(dir + "/secret"); err == nil {
		t.Fatal("returned a file that is not a public key")
	}
	os.WriteFile(dir+"/ok.pub", []byte("ssh-ed25519 AAAAC3Nza kitepanel-deploy@a.test\n"), 0o600)
	if k, err := readPublicKey(dir + "/ok.pub"); err != nil || k != "ssh-ed25519 AAAAC3Nza kitepanel-deploy@a.test" {
		t.Fatal(k, err)
	}
}
