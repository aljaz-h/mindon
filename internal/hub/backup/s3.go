package backup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// S3 is the destination for off-site backups. Any S3-compatible service
// works (AWS, Backblaze B2, Cloudflare R2, MinIO, Wasabi, Garage).
type S3 struct {
	Endpoint  string `json:"endpoint"` // https://s3.eu-central-1.amazonaws.com
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey,omitempty"`
	// PathStyle puts the bucket in the path (MinIO, Garage) instead of the
	// host name.
	PathStyle bool `json:"pathStyle"`
}

// s3Client signs requests with AWS Signature Version 4. Hand-rolled to keep
// the image small; see docs/decisions.md.
type s3Client struct {
	cfg  S3
	http *http.Client
	now  func() time.Time
}

func newS3(cfg S3) (*s3Client, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, errors.New("S3 needs an endpoint, bucket, access key and secret key")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if !strings.Contains(cfg.Endpoint, "://") {
		cfg.Endpoint = "https://" + cfg.Endpoint
	}
	cfg.Endpoint = strings.TrimRight(cfg.Endpoint, "/")
	return &s3Client{cfg: cfg, http: &http.Client{Timeout: 30 * time.Minute}, now: time.Now}, nil
}

// objectURL builds the URL for a key ("" for the bucket itself).
func (c *s3Client) objectURL(key string) (*url.URL, error) {
	u, err := url.Parse(c.cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("S3 endpoint: %w", err)
	}
	escaped := s3Escape(key)
	if c.cfg.PathStyle {
		u.Path = "/" + c.cfg.Bucket + "/" + key
		u.RawPath = "/" + c.cfg.Bucket + "/" + escaped
	} else {
		u.Host = c.cfg.Bucket + "." + u.Host
		u.Path = "/" + key
		u.RawPath = "/" + escaped
	}
	return u, nil
}

// s3Escape is URI-encoding as SigV4 wants it: everything but unreserved
// characters, with "/" kept.
func s3Escape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~', c == '/':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// sign adds x-amz-date, x-amz-content-sha256 and Authorization.
func (c *s3Client) sign(req *http.Request, payloadHash string) {
	t := c.now().UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	names := []string{"host"}
	vals := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if lk == "x-amz-date" || lk == "x-amz-content-sha256" || lk == "range" || lk == "content-type" || strings.HasPrefix(lk, "x-amz-meta-") {
			names = append(names, lk)
			vals[lk] = strings.TrimSpace(strings.Join(v, ","))
		}
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, n := range names {
		canonHeaders.WriteString(n + ":" + vals[n] + "\n")
	}
	signed := strings.Join(names, ";")

	// Canonical query: keys and values encoded, sorted by key.
	q := req.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var cq []string
	for _, k := range keys {
		for _, v := range q[k] {
			cq = append(cq, strings.ReplaceAll(s3Escape(k), "/", "%2F")+"="+strings.ReplaceAll(s3Escape(v), "/", "%2F"))
		}
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canon := strings.Join([]string{req.Method, path, strings.Join(cq, "&"), canonHeaders.String(), signed, payloadHash}, "\n")
	scope := day + "/" + c.cfg.Region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex([]byte(canon))
	k := hmacSHA256([]byte("AWS4"+c.cfg.SecretKey), day)
	k = hmacSHA256(k, c.cfg.Region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.cfg.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

func (c *s3Client) do(req *http.Request, payloadHash string) (*http.Response, error) {
	c.sign(req, payloadHash)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		var e struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		}
		if xml.Unmarshal(body, &e) == nil && e.Code != "" {
			return nil, fmt.Errorf("S3 %s: %s %s", resp.Status, e.Code, e.Message)
		}
		return nil, fmt.Errorf("S3 answered %s", resp.Status)
	}
	return resp, nil
}

func (c *s3Client) key(name string) string {
	p := strings.Trim(c.cfg.Prefix, "/")
	if p == "" {
		return name
	}
	return p + "/" + name
}

// Put uploads a file. The payload hash is computed first so the signature
// covers the content (no UNSIGNED-PAYLOAD).
func (c *s3Client) Put(ctx context.Context, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	u, err := c.objectURL(c.key(name))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), f)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/vnd.sqlite3")
	resp, err := c.do(req, hex.EncodeToString(h.Sum(nil)))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// List returns object names (without the prefix) that start with start.
func (c *s3Client) List(ctx context.Context, start string) ([]string, error) {
	var out []string
	token := ""
	for {
		u, err := c.objectURL("")
		if err != nil {
			return nil, err
		}
		q := url.Values{"list-type": {"2"}, "prefix": {c.key(start)}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.do(req, emptySHA256)
		if err != nil {
			return nil, err
		}
		var res struct {
			Contents []struct {
				Key string `xml:"Key"`
			} `xml:"Contents"`
			IsTruncated bool   `xml:"IsTruncated"`
			Next        string `xml:"NextContinuationToken"`
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&res)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("S3 list: %w", err)
		}
		prefix := c.key("")
		for _, o := range res.Contents {
			out = append(out, strings.TrimPrefix(o.Key, prefix))
		}
		if !res.IsTruncated || res.Next == "" {
			return out, nil
		}
		token = res.Next
	}
}

// Delete removes an object.
func (c *s3Client) Delete(ctx context.Context, name string) error {
	u, err := c.objectURL(c.key(name))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req, emptySHA256)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
