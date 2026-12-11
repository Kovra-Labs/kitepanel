// Package s3fake is an in-memory S3 bucket for tests.
package s3fake

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Server is a path-style, in-memory bucket that checks requests carry the access key.
type Server struct {
	mu      sync.Mutex
	bucket  string
	key     string
	Objs    map[string][]byte
	Uploads map[string]map[int][]byte
}

func New(bucket, accessKey string) *Server {
	return &Server{bucket: bucket, key: accessKey, Objs: map[string][]byte{}, Uploads: map[string]map[int][]byte{}}
}

func (f *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential="+f.key+"/") {
		w.WriteHeader(403)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/"+f.bucket+"/")
	q := r.URL.Query()
	switch {
	case r.Method == "GET" && q.Get("list-type") == "2":
		type c struct {
			Key, LastModified string
			Size              int
		}
		var l struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []c
		}
		for k, v := range f.Objs {
			if strings.HasPrefix(k, q.Get("prefix")) {
				l.Contents = append(l.Contents, c{k, "2026-01-02T03:04:05.000Z", len(v)})
			}
		}
		sort.Slice(l.Contents, func(i, j int) bool { return l.Contents[i].Key < l.Contents[j].Key })
		xml.NewEncoder(w).Encode(l)
	case r.Method == "POST" && q.Has("uploads"):
		id := fmt.Sprint(len(f.Uploads) + 1)
		f.Uploads[id] = map[int][]byte{}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == "PUT" && q.Has("uploadId"):
		var n int
		fmt.Sscan(q.Get("partNumber"), &n)
		b, _ := io.ReadAll(r.Body)
		f.Uploads[q.Get("uploadId")][n] = b
		w.Header().Set("ETag", fmt.Sprintf(`"%d"`, n))
	case r.Method == "POST" && q.Has("uploadId"):
		parts := f.Uploads[q.Get("uploadId")]
		var all []byte
		for i := 1; i <= len(parts); i++ {
			all = append(all, parts[i]...)
		}
		f.Objs[key] = all
		io.WriteString(w, "<CompleteMultipartUploadResult/>")
	case r.Method == "PUT":
		b, _ := io.ReadAll(r.Body)
		f.Objs[key] = b
	case r.Method == "GET":
		b, ok := f.Objs[key]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, "<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>")
			return
		}
		w.Write(b)
	case r.Method == "DELETE":
		delete(f.Objs, key)
		w.WriteHeader(204)
	}
}
