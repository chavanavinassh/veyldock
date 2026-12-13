// Package objstore implements an S3-compatible (AWS S3 / MinIO / Cloudflare R2)
// object storage client using pure Go stdlib AWS Signature V4 requests.
package objstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config holds S3 / MinIO / Cloudflare R2 connection settings.
type Config struct {
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"-"`
	HasSecret bool   `json:"hasSecret"`
	Prefix    string `json:"prefix"`
	PathStyle bool   `json:"pathStyle"`
}

// Client is a pure-Go AWS SigV4 HTTP client implementing storage.AttachmentObjectStore.
type Client struct {
	mu     sync.RWMutex
	cfg    Config
	http   *http.Client
	nowFn  func() time.Time
}

// New creates a new S3 client with the provided initial configuration.
func New(cfg Config) *Client {
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	cfg.Prefix = strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	return &Client{
		cfg:   cfg,
		http:  &http.Client{Timeout: 30 * time.Second},
		nowFn: func() time.Time { return time.Now().UTC() },
	}
}

// Enabled reports whether S3 offloading is configured and active.
func (c *Client) Enabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg.Enabled && c.cfg.Endpoint != "" && c.cfg.Bucket != "" && c.cfg.AccessKey != "" && c.cfg.SecretKey != ""
}

// Config returns a copy of current configuration without exposing SecretKey if masked separately.
func (c *Client) Config() Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	cp := c.cfg
	cp.HasSecret = cp.SecretKey != ""
	return cp
}

// PutAttachment uploads attachment binary bytes under <prefix>/<emailID>/<attachmentID>-<filename>.
func (c *Client) PutAttachment(ctx context.Context, emailID, attachmentID, filename, contentType string, data []byte) (string, error) {
	safeName := strings.ReplaceAll(filepath.Base(strings.TrimSpace(filename)), " ", "_")
	if safeName == "" || safeName == "." || safeName == ".." {
		safeName = "file"
	}
	prefix := c.Config().Prefix
	if prefix == "" {
		prefix = "attachments"
	}
	key := fmt.Sprintf("%s/%s/%s-%s", prefix, emailID, attachmentID, safeName)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if err := c.PutObject(ctx, key, contentType, data); err != nil {
		return "", err
	}
	return key, nil
}

// GetAttachment downloads attachment bytes stored at key.
func (c *Client) GetAttachment(ctx context.Context, key string) ([]byte, error) {
	return c.GetObject(ctx, key)
}

// DeleteAttachment removes attachment object at key.
func (c *Client) DeleteAttachment(ctx context.Context, key string) error {
	return c.DeleteObject(ctx, key)
}

// PutObject uploads raw bytes to S3 key using AWS Signature V4.
func (c *Client) PutObject(ctx context.Context, key, contentType string, data []byte) error {
	if !c.Enabled() {
		return errors.New("S3 object storage is not enabled or missing credentials")
	}
	req, err := c.newSignedRequest(ctx, http.MethodPut, key, contentType, data)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("S3 PUT %s failed (%d): %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// GetObject downloads bytes from S3 key using AWS Signature V4.
func (c *Client) GetObject(ctx context.Context, key string) ([]byte, error) {
	if !c.Enabled() {
		return nil, errors.New("S3 object storage is not enabled")
	}
	req, err := c.newSignedRequest(ctx, http.MethodGet, key, "", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("S3 GET %s returned HTTP %d", key, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// DeleteObject deletes object key from S3.
func (c *Client) DeleteObject(ctx context.Context, key string) error {
	if !c.Enabled() {
		return nil
	}
	req, err := c.newSignedRequest(ctx, http.MethodDelete, key, "", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != 404 {
		return fmt.Errorf("S3 DELETE %s returned HTTP %d", key, resp.StatusCode)
	}
	return nil
}

// TestConnection performs a HEAD bucket request to verify S3 reachability & credentials.
func (c *Client) TestConnection(ctx context.Context) error {
	if !c.Enabled() {
		return errors.New("S3 endpoint, bucket, access key, and secret key are required")
	}
	req, err := c.newSignedRequest(ctx, http.MethodHead, "", "", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("S3 bucket check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) newSignedRequest(ctx context.Context, method, key, contentType string, body []byte) (*http.Request, error) {
	c.mu.RLock()
	cfg := c.cfg
	c.mu.RUnlock()

	ep, err := url.Parse(cfg.Endpoint)
	if err != nil || ep.Host == "" {
		return nil, errors.New("invalid S3 endpoint URL")
	}

	cleanKey := strings.TrimLeft(key, "/")
	encodedKey := encodeS3Path(cleanKey)

	u := *ep
	if cfg.PathStyle {
		basePath := strings.TrimRight(u.Path, "/")
		if cleanKey != "" {
			u.Path = basePath + "/" + cfg.Bucket + "/" + encodedKey
		} else {
			u.Path = basePath + "/" + cfg.Bucket
		}
	} else {
		u.Host = cfg.Bucket + "." + u.Host
		if cleanKey != "" {
			u.Path = "/" + encodedKey
		} else {
			u.Path = "/"
		}
	}

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	now := c.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadSum := sha256.Sum256(body)
	payloadHash := hex.EncodeToString(payloadSum[:])

	req.Header.Set("Host", u.Host)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	canonicalHeaders, signedHeaders := buildCanonicalHeaders(req, u.Host)
	canonicalReq := strings.Join([]string{
		method,
		u.EscapedPath(),
		u.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	canonSum := sha256.Sum256([]byte(canonicalReq))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, cfg.Region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(canonSum[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+cfg.SecretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(cfg.Region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	sig := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		cfg.AccessKey, scope, signedHeaders, sig,
	)
	req.Header.Set("Authorization", authHeader)
	return req, nil
}

func encodeS3Path(key string) string {
	if key == "" {
		return ""
	}
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func buildCanonicalHeaders(req *http.Request, host string) (string, string) {
	hdrs := map[string]string{
		"host":                 host,
		"x-amz-date":           req.Header.Get("x-amz-date"),
		"x-amz-content-sha256": req.Header.Get("x-amz-content-sha256"),
	}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		hdrs["content-type"] = strings.TrimSpace(ct)
	}
	keys := make([]string, 0, len(hdrs))
	for k := range hdrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(':')
		b.WriteString(hdrs[k])
		b.WriteByte('\n')
	}
	return b.String(), strings.Join(keys, ";")
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}
