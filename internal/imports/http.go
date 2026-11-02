package imports

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultUserAgent = "MyPrintables/0.1 (+https://github.com/liyu1981/my-printables)"

// SafeClient is an HTTP client that refuses to connect to private or
// link-local addresses, including after DNS resolution. It is used for all
// provider metadata and file downloads.
type SafeClient struct {
	client *http.Client
}

func NewSafeClient() *SafeClient {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           safeDialContext(dialer),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return newSafeClient(transport)
}

// NewSafeClientWithRoundTripper is used by tests to serve provider fixtures.
func NewSafeClientWithRoundTripper(rt http.RoundTripper) *SafeClient {
	return newSafeClient(rt)
}

func newSafeClient(rt http.RoundTripper) *SafeClient {
	return &SafeClient{client: &http.Client{
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || req.URL.Host == "" {
				return errors.New("provider redirected to an unsafe URL")
			}
			if req.URL.User != nil {
				return errors.New("provider redirected to a URL with credentials")
			}
			return nil
		},
	}}
}

func safeDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if blockedHost(host) {
			return nil, fmt.Errorf("refusing to connect to %s", host)
		}
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IP{ip}
		} else {
			resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, entry := range resolved {
				ips = append(ips, entry.IP)
			}
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("could not resolve %s", host)
		}
		for _, ip := range ips {
			if blockedIP(ip) {
				return nil, fmt.Errorf("refusing to connect to private address for %s", host)
			}
		}
		// Prefer IPv4; unreachable IPv6 routes are common on home NAS boxes.
		for i := 0; i < len(ips); i++ {
			for j := i + 1; j < len(ips); j++ {
				if ips[i].To4() == nil && ips[j].To4() != nil {
					ips[i], ips[j] = ips[j], ips[i]
				}
			}
		}
		var lastErr error
		for _, ip := range ips {
			attemptCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			conn, err := dialer.DialContext(attemptCtx, network, net.JoinHostPort(ip.String(), port))
			cancel()
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

func blockedHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal")
}

func blockedIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

func checkURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("invalid provider URL")
	}
	if u.Scheme != "https" {
		return errors.New("provider URLs must use HTTPS")
	}
	if u.Host == "" || u.User != nil {
		return errors.New("invalid provider URL")
	}
	return nil
}

// GetJSON fetches a JSON document with a size cap.
func (c *SafeClient) GetJSON(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64, out any) error {
	body, _, err := c.get(ctx, rawURL, headers, maxBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return newError("provider_invalid_response", "The provider returned an unexpected response.", 502)
	}
	return nil
}

func (c *SafeClient) get(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64) ([]byte, string, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, "", newError("invalid_url", err.Error(), 400)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", newError("invalid_url", "Invalid provider URL.", 400)
	}
	applyHeaders(req, headers)
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", newError("provider_timeout", "The provider took too long to respond.", 504)
		}
		return nil, "", newError("provider_unreachable", "Could not reach the provider.", 502)
	}
	defer resp.Body.Close()
	contentType := resp.Header.Get("Content-Type")
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", newError("provider_unreachable", "Could not read the provider response.", 502)
	}
	if int64(len(body)) > maxBytes {
		return nil, "", newError("provider_response_too_large", "The provider response is too large.", 502)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", statusError(resp, contentType, body)
	}
	return body, contentType, nil
}

// PostJSON sends a JSON request with a size cap.
func (c *SafeClient) PostJSON(ctx context.Context, rawURL string, headers map[string]string, payload []byte, maxBytes int64) ([]byte, string, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, "", newError("invalid_url", err.Error(), 400)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, "", newError("invalid_url", "Invalid provider URL.", 400)
	}
	applyHeaders(req, headers)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", newError("provider_timeout", "The provider took too long to respond.", 504)
		}
		return nil, "", newError("provider_unreachable", "Could not reach the provider.", 502)
	}
	defer resp.Body.Close()
	contentType := resp.Header.Get("Content-Type")
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", newError("provider_unreachable", "Could not read the provider response.", 502)
	}
	if int64(len(body)) > maxBytes {
		return nil, "", newError("provider_response_too_large", "The provider response is too large.", 502)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", statusError(resp, contentType, body)
	}
	return body, contentType, nil
}

// DownloadToTemp downloads a provider file into dir and returns its path,
// size, SHA-256, and content type. The caller owns the returned file.
func (c *SafeClient) DownloadToTemp(ctx context.Context, dir, rawURL string, headers map[string]string, maxBytes int64) (path string, size int64, sum string, contentType string, err error) {
	if err := checkURL(rawURL); err != nil {
		return "", 0, "", "", newError("invalid_url", err.Error(), 400)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, "", "", newError("invalid_url", "Invalid provider URL.", 400)
	}
	applyHeaders(req, headers)
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, "", "", newError("provider_timeout", "The download took too long.", 504)
		}
		return "", 0, "", "", newError("download_failed", "Could not download a file from the provider.", 502)
	}
	defer resp.Body.Close()
	contentType = resp.Header.Get("Content-Type")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return "", 0, "", "", statusError(resp, contentType, body)
	}
	if resp.ContentLength > maxBytes && resp.ContentLength > 0 {
		return "", 0, "", "", newError("file_too_large", "The provider file exceeds the import size limit.", 400)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, "", "", newError("storage_error", "Could not prepare import storage.", 500)
	}
	ext := extensionFor(rawURL, contentType)
	f, err := os.CreateTemp(dir, "download-*"+ext)
	if err != nil {
		return "", 0, "", "", newError("storage_error", "Could not prepare import storage.", 500)
	}
	path = f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(path)
		}
	}()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		err = newError("download_failed", "The provider download was interrupted.", 502)
		return
	}
	if closeErr != nil {
		err = newError("storage_error", "Could not finish writing the downloaded file.", 500)
		return
	}
	if n > maxBytes {
		err = newError("file_too_large", "The provider file exceeds the import size limit.", 400)
		return
	}
	if n == 0 {
		err = newError("empty_file", "The provider returned an empty file.", 502)
		return
	}
	return path, n, hex.EncodeToString(h.Sum(nil)), contentType, nil
}

func applyHeaders(req *http.Request, headers map[string]string) {
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			continue
		}
		req.Header.Set(k, v)
	}
}

func statusError(resp *http.Response, contentType string, body []byte) error {
	text := strings.ToLower(string(body))
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusTooManyRequests:
		e := newError("provider_rate_limited", "The provider is rate-limiting requests. Wait a moment and retry.", 429)
		e.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		return e
	case http.StatusForbidden, http.StatusServiceUnavailable:
		if strings.Contains(strings.ToLower(contentType), "text/html") || isChallenge(contentType, text, resp.Header) {
			return ErrBlocked
		}
		return newError("provider_forbidden", "The provider refused this request.", 502)
	}
	if isChallenge(contentType, text, resp.Header) {
		return ErrBlocked
	}
	message := "The provider returned an error."
	if msg := providerErrorMessage(body); msg != "" {
		message = msg
	}
	return newError("provider_error", message, 502)
}

func isChallenge(contentType, lowerBody string, header http.Header) bool {
	if strings.Contains(strings.ToLower(header.Get("Cf-Mitigated")), "challenge") {
		return true
	}
	if !strings.Contains(strings.ToLower(contentType), "text/html") &&
		!strings.Contains(lowerBody, "cloudflare") &&
		!strings.Contains(lowerBody, "captcha") {
		return false
	}
	return strings.Contains(lowerBody, "just a moment") || strings.Contains(lowerBody, "cf-chl") ||
		strings.Contains(lowerBody, "captcha") || strings.Contains(lowerBody, "attention required") ||
		strings.Contains(lowerBody, "cloudflare")
}

func providerErrorMessage(body []byte) string {
	var doc struct {
		Error   any `json:"error"`
		Detail  any `json:"detail"`
		Message any `json:"message"`
		Errors  any `json:"errors"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	for _, v := range []any{doc.Error, doc.Detail, doc.Message} {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	if list, ok := doc.Errors.([]any); ok && len(list) > 0 {
		if first, ok := list[0].(map[string]any); ok {
			if s, ok := first["message"].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if n, err := strconv.Atoi(value); err == nil && n > 0 {
		if n > 300 {
			n = 300
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d := time.Until(t)
		if d > 0 && d < 5*time.Minute {
			return d
		}
	}
	return 0
}

func extensionFor(rawURL, contentType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(filepath.Ext(u.Path))
		switch ext {
		case ".stl", ".3mf", ".obj", ".ply", ".glb", ".gltf", ".step", ".stp", ".gcode", ".gco", ".g",
			".jpg", ".jpeg", ".png", ".webp", ".pdf", ".txt", ".md", ".zip":
			return ext
		}
	}
	for _, mediaType := range strings.Split(contentType, ";") {
		switch strings.TrimSpace(strings.ToLower(mediaType)) {
		case "image/jpeg":
			return ".jpg"
		case "image/png":
			return ".png"
		case "image/webp":
			return ".webp"
		case "application/pdf":
			return ".pdf"
		case "application/zip":
			return ".zip"
		}
	}
	if exts, err := mime.ExtensionsByType(contentType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}
