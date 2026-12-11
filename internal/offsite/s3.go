// Package offsite copies backups to S3-compatible storage (AWS S3, Cloudflare R2,
// Backblaze B2, Wasabi, MinIO, ...) with AWS Signature V4, and encrypts them on the way.
package offsite

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Config is one bucket. Endpoint is a host name (and port), always reached over HTTPS.
type Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PathStyle bool // https://endpoint/bucket/key instead of https://bucket.endpoint/key
}

type Object struct {
	Key      string `json:"key"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// Test hooks: plain HTTP and loopback endpoints are refused outside tests.
var (
	Scheme       = "https"
	AllowPrivate = false
)

const (
	multipartAt = 256 << 20
	minPart     = 64 << 20
	maxParts    = 9000
)

type Client struct {
	cfg  Config
	http *http.Client
	now  func() time.Time
}

func New(cfg Config) *Client {
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	return &Client{cfg: cfg, now: time.Now, http: &http.Client{
		Timeout:       0, // big uploads: each request has its own context
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, Control: dialGuard}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 5 * time.Minute,
			MaxIdleConnsPerHost:   4,
		},
	}}
}

// dialGuard keeps the root agent away from itself and from cloud metadata services.
func dialGuard(_, address string, _ syscall.RawConn) error {
	if AllowPrivate {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return errBlocked
	}
	return nil
}

func (c *Client) objectURL(key string, q url.Values) *url.URL {
	u := &url.URL{Scheme: Scheme}
	path := "/" + key
	host, _, err := net.SplitHostPort(c.cfg.Endpoint)
	if err != nil {
		host = c.cfg.Endpoint
	}
	// An IP address cannot carry the bucket as a subdomain.
	if c.cfg.PathStyle || net.ParseIP(host) != nil {
		u.Host = c.cfg.Endpoint
		path = "/" + c.cfg.Bucket + path
	} else {
		u.Host = c.cfg.Bucket + "." + c.cfg.Endpoint
	}
	u.Path = path
	u.RawPath = encodePath(path)
	u.RawQuery = canonicalQuery(q)
	return u
}

// do signs and sends one request; body may be nil. Errors never include the secret.
func (c *Client) do(ctx context.Context, method, key string, q url.Values, body io.Reader, size int64, hdr map[string]string) (*http.Response, error) {
	u := c.objectURL(key, q)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.URL = u
	if body != nil {
		req.ContentLength = size
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c.sign(req, "UNSIGNED-PAYLOAD")
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, errBlocked) {
			return nil, errBlocked
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, fmt.Errorf("cannot reach %s: %w", c.cfg.Endpoint, ue.Err)
		}
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		return nil, apiError(res)
	}
	return res, nil
}

func apiError(res *http.Response) error {
	var e struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<10))
	_ = xml.Unmarshal(b, &e)
	if e.Code != "" {
		return statusError{res.StatusCode, fmt.Sprintf("storage error %d %s: %s", res.StatusCode, e.Code, truncate(e.Message, 200))}
	}
	return statusError{res.StatusCode, fmt.Sprintf("storage error %d", res.StatusCode)}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// sign adds AWS Signature V4 headers.
func (c *Client) sign(req *http.Request, payloadHash string) {
	now := c.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	day := now.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Host = req.URL.Host

	names := []string{"host"}
	vals := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if lk == "content-length" || lk == "user-agent" || lk == "accept-encoding" {
			continue
		}
		names = append(names, lk)
		vals[lk] = strings.TrimSpace(strings.Join(v, ","))
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, n := range names {
		ch.WriteString(n + ":" + vals[n] + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery, ch.String(), signed, payloadHash}, "\n")
	scope := day + "/" + c.cfg.Region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hexSHA([]byte(canonical))
	k := hmacSHA([]byte("AWS4"+c.cfg.SecretKey), day)
	k = hmacSHA(k, c.cfg.Region)
	k = hmacSHA(k, "s3")
	k = hmacSHA(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.cfg.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

func hmacSHA(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

func hexSHA(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// uriEncode is SigV4's encoding: everything but A-Z a-z 0-9 - . _ ~ (and / when keepSlash).
func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '.' || ch == '_' || ch == '~' || (keepSlash && ch == '/') {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func encodePath(p string) string { return uriEncode(p, true) }

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		for _, v := range q[k] {
			parts = append(parts, uriEncode(k, false)+"="+uriEncode(v, false))
		}
	}
	return strings.Join(parts, "&")
}

// Put uploads a file; large files go up in parts so a failure only repeats one part.
func (c *Client) Put(ctx context.Context, key string, f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Size() < multipartAt {
		return c.retry(ctx, func() error {
			res, err := c.do(ctx, "PUT", key, nil, io.NewSectionReader(f, 0, fi.Size()), fi.Size(), map[string]string{"Content-Type": "application/octet-stream"})
			if err == nil {
				res.Body.Close()
			}
			return err
		})
	}
	return c.putMultipart(ctx, key, f, fi.Size())
}

// retry repeats fn after server errors and dropped connections only; a refused key, a
// missing bucket or a blocked address fails at once. It never waits past ctx's deadline.
func (c *Client) retry(ctx context.Context, fn func() error) error {
	var err error
	for i := 0; i < 3; i++ {
		if err = fn(); err == nil || ctx.Err() != nil || !retryable(err) {
			return err
		}
		wait := time.Duration(2<<i) * time.Second
		if d, ok := ctx.Deadline(); ok && time.Until(d) < wait+time.Second {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
	return err
}

// statusError is an answer from the storage service.
type statusError struct {
	code int
	msg  string
}

func (e statusError) Error() string { return e.msg }

func retryable(err error) bool {
	var se statusError
	if errors.As(err, &se) {
		return se.code >= 500 || se.code == 429
	}
	return !errors.Is(err, errBlocked)
}

var errBlocked = errors.New("this storage address is not allowed")

func (c *Client) putMultipart(ctx context.Context, key string, f *os.File, size int64) error {
	res, err := c.do(ctx, "POST", key, url.Values{"uploads": {""}}, nil, 0, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&init)
	res.Body.Close()
	if err != nil || init.UploadID == "" {
		return errors.New("storage did not start the upload")
	}
	abort := func() {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if r, err := c.do(actx, "DELETE", key, url.Values{"uploadId": {init.UploadID}}, nil, 0, nil); err == nil {
			r.Body.Close()
		}
	}
	part := max(int64(minPart), (size+maxParts-1)/maxParts)
	type done struct {
		XMLName    xml.Name `xml:"Part"`
		PartNumber int      `xml:"PartNumber"`
		ETag       string   `xml:"ETag"`
	}
	var parts []done
	for n, off := 1, int64(0); off < size; n, off = n+1, off+part {
		ln := min(part, size-off)
		var etag string
		err := c.retry(ctx, func() error {
			r, err := c.do(ctx, "PUT", key, url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {init.UploadID}}, io.NewSectionReader(f, off, ln), ln, nil)
			if err != nil {
				return err
			}
			r.Body.Close()
			etag = r.Header.Get("ETag")
			return nil
		})
		if err != nil {
			abort()
			return err
		}
		parts = append(parts, done{PartNumber: n, ETag: etag})
	}
	body, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []done
	}{Parts: parts})
	res, err = c.do(ctx, "POST", key, url.Values{"uploadId": {init.UploadID}}, bytes.NewReader(body), int64(len(body)), map[string]string{"Content-Type": "application/xml"})
	if err != nil {
		abort()
		return err
	}
	// S3 can answer 200 with an error document for CompleteMultipartUpload.
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if bytes.Contains(b, []byte("<Error>")) {
		abort()
		return errors.New("storage could not finish the upload")
	}
	return nil
}

// List returns every object below prefix, oldest key first.
func (c *Client) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	token := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {"1000"}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		res, err := c.do(ctx, "GET", "", q, nil, 0, nil)
		if err != nil {
			return nil, err
		}
		var l struct {
			Contents []struct {
				Key          string `xml:"Key"`
				Size         int64  `xml:"Size"`
				LastModified string `xml:"LastModified"`
			} `xml:"Contents"`
			Truncated bool   `xml:"IsTruncated"`
			Next      string `xml:"NextContinuationToken"`
		}
		err = xml.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&l)
		res.Body.Close()
		if err != nil {
			return nil, errors.New("storage sent an unreadable list")
		}
		for _, o := range l.Contents {
			t, _ := time.Parse(time.RFC3339, o.LastModified)
			out = append(out, Object{Key: o.Key, Size: o.Size, Modified: t.Unix()})
		}
		if !l.Truncated || l.Next == "" {
			break
		}
		token = l.Next
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Get streams an object into w.
func (c *Client) Get(ctx context.Context, key string, w io.Writer) error {
	res, err := c.do(ctx, "GET", key, nil, nil, 0, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(w, res.Body)
	return err
}

func (c *Client) Delete(ctx context.Context, key string) error {
	res, err := c.do(ctx, "DELETE", key, nil, nil, 0, nil)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}
