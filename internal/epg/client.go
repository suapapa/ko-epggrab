package epg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

// DefaultUserAgent matches a modern desktop Chrome browser.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

// ClientOptions configures an HTTPClient instance for a provider.
type ClientOptions struct {
	Referer       string
	TPS           float64
	Timeout       time.Duration
	RetryAttempts int
	RetryBackoff  time.Duration
	HTTPProxy     string
	ExtraHeaders  map[string]string
	Logf          LogFunc
}

// HTTPClient performs rate-limited, retried HTTP requests for EPG providers.
type HTTPClient struct {
	client        *http.Client
	limiter       *rate.Limiter
	referer       string
	extraHeaders  map[string]string
	retryAttempts int
	retryBackoff  time.Duration
	logf          LogFunc
}

// NewHTTPClient creates a configured HTTPClient.
func NewHTTPClient(opts ClientOptions) (*HTTPClient, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	retryAttempts := opts.RetryAttempts
	if retryAttempts <= 0 {
		retryAttempts = 3
	}
	retryBackoff := opts.RetryBackoff
	if retryBackoff <= 0 {
		retryBackoff = 500 * time.Millisecond
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxyStr := strings.TrimSpace(opts.HTTPProxy); proxyStr != "" {
		proxyURL, err := url.Parse(proxyStr)
		if err != nil {
			return nil, fmt.Errorf("invalid http_proxy %q: %w", proxyStr, err)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}

	var limiter *rate.Limiter
	if opts.TPS > 0 {
		limiter = rate.NewLimiter(rate.Limit(opts.TPS), 1)
	}

	headers := make(map[string]string, len(opts.ExtraHeaders))
	for k, v := range opts.ExtraHeaders {
		headers[k] = v
	}

	return &HTTPClient{
		client: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
		limiter:       limiter,
		referer:       opts.Referer,
		extraHeaders:  headers,
		retryAttempts: retryAttempts,
		retryBackoff:  retryBackoff,
		logf:          opts.Logf,
	}, nil
}

// NewHTTPClientWithTransport creates an HTTPClient backed by a custom RoundTripper (for testing).
func NewHTTPClientWithTransport(rt http.RoundTripper, opts ClientOptions) *HTTPClient {
	hc, _ := NewHTTPClient(opts)
	hc.client.Transport = rt
	hc.limiter = nil
	return hc
}

// DoBytes executes an HTTP request with rate limiting and retry.
func (c *HTTPClient) DoBytes(ctx context.Context, method, rawURL string, params url.Values, body io.Reader, contentType string) ([]byte, error) {
	fullURL := rawURL
	if len(params) > 0 {
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, fmt.Errorf("parse url %q: %w", rawURL, err)
		}
		q := u.Query()
		for k, vs := range params {
			q.Del(k)
			for _, v := range vs {
				q.Add(k, v)
			}
		}
		u.RawQuery = q.Encode()
		fullURL = u.String()
	}

	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
	}

	var lastErr error
	for attempt := 1; attempt <= c.retryAttempts; attempt++ {
		if c.limiter != nil {
			if err := c.limiter.Wait(ctx); err != nil {
				return nil, err
			}
		}

		var reqBody io.Reader
		if bodyBytes != nil {
			reqBody = strings.NewReader(string(bodyBytes))
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, reqBody)
		if err != nil {
			return nil, fmt.Errorf("build request %s %s: %w", method, fullURL, err)
		}

		req.Header.Set("User-Agent", DefaultUserAgent)
		req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9,en-US;q=0.8,en;q=0.7")
		if c.referer != "" {
			req.Header.Set("Referer", c.referer)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range c.extraHeaders {
			req.Header.Set(k, v)
		}

		resp, err := c.client.Do(req)
		if err != nil {
			lastErr = err
		} else {
			data, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
			} else if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return data, nil
			} else {
				lastErr = fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
			}
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt < c.retryAttempts {
			if c.logf != nil {
				c.logf("WARN request failed, retrying %d/%d: %s %s (%v)", attempt, c.retryAttempts-1, method, fullURL, lastErr)
			}
			wait := c.retryBackoff * time.Duration(attempt)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}

	return nil, fmt.Errorf("request failed after %d attempts (%s %s): %w", c.retryAttempts, method, fullURL, lastErr)
}

// GetText sends a GET request and returns the response body as a string.
func (c *HTTPClient) GetText(ctx context.Context, rawURL string, params url.Values) (string, error) {
	b, err := c.DoBytes(ctx, http.MethodGet, rawURL, params, nil, "")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// GetJSON sends a GET request and JSON-decodes the response into out.
func (c *HTTPClient) GetJSON(ctx context.Context, rawURL string, params url.Values, out any) error {
	b, err := c.DoBytes(ctx, http.MethodGet, rawURL, params, nil, "")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decode json from %s: %w", rawURL, err)
	}
	return nil
}

// PostFormText sends an application/x-www-form-urlencoded POST request and returns the response body as a string.
func (c *HTTPClient) PostFormText(ctx context.Context, rawURL string, form url.Values) (string, error) {
	b, err := c.DoBytes(ctx, http.MethodPost, rawURL, nil, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
