package synapse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Endpoints for Synapse production and staging. Staging is a copy of
// production, so the same Synapse IDs exist in both.
const (
	ProductionRepoEndpoint = "https://repo-prod.prod.sagebase.org/repo/v1"
	ProductionFileEndpoint = "https://file-prod.prod.sagebase.org/file/v1"
	StagingRepoEndpoint    = "https://repo-staging.prod.sagebase.org/repo/v1"
	StagingFileEndpoint    = "https://file-staging.prod.sagebase.org/file/v1"
)

// Options configures a Client.
type Options struct {
	// AuthToken is a Synapse personal access token.
	AuthToken string
	// RepoEndpoint is the repository service base URL, e.g.
	// https://repo-prod.prod.sagebase.org/repo/v1. Defaults to production.
	RepoEndpoint string
	// FileEndpoint is the file service base URL, e.g.
	// https://file-prod.prod.sagebase.org/file/v1. Defaults to production.
	FileEndpoint string
	// UserAgent is sent with every request.
	UserAgent string
	// HTTPClient overrides the HTTP client. Defaults to a client with a timeout.
	HTTPClient *http.Client
	// MaxRetries is how many times a throttled or unavailable request is
	// retried. Defaults to 5. Set a negative value to disable retries.
	MaxRetries int
	// RetryBaseDelay is the first retry delay; it doubles on each retry.
	// Defaults to one second.
	RetryBaseDelay time.Duration
	// PollInterval is how often asynchronous jobs are polled. Defaults to one
	// second.
	PollInterval time.Duration
}

// Client is an HTTP client for the Synapse REST API.
type Client struct {
	httpClient     *http.Client
	baseURL        string
	fileURL        string
	authToken      string
	userAgent      string
	maxRetries     int
	retryBaseDelay time.Duration
	pollInterval   time.Duration

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

// NewClient creates a new Synapse API client for production, authenticated
// with a personal access token.
func NewClient(authToken string) *Client {
	return NewClientWithOptions(Options{AuthToken: authToken})
}

// NewClientWithOptions creates a new Synapse API client.
func NewClientWithOptions(o Options) *Client {
	c := &Client{
		httpClient:     o.HTTPClient,
		baseURL:        strings.TrimRight(o.RepoEndpoint, "/"),
		fileURL:        strings.TrimRight(o.FileEndpoint, "/"),
		authToken:      o.AuthToken,
		userAgent:      o.UserAgent,
		maxRetries:     o.MaxRetries,
		retryBaseDelay: o.RetryBaseDelay,
		pollInterval:   o.PollInterval,
		locks:          map[string]*sync.Mutex{},
	}
	if c.httpClient == nil {
		// Go keeps idle connections for 90s by default, longer than the 60s
		// after which AWS load balancers (in front of Synapse) drop them.
		// Reusing a dropped connection fails the request with a reset.
		client := &http.Client{Timeout: 5 * time.Minute}
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			transport := t.Clone()
			transport.IdleConnTimeout = 30 * time.Second
			client.Transport = transport
		}
		c.httpClient = client
	}
	if c.baseURL == "" {
		c.baseURL = ProductionRepoEndpoint
	}
	if c.fileURL == "" {
		c.fileURL = ProductionFileEndpoint
	}
	if c.userAgent == "" {
		c.userAgent = "terraform-provider-synapse"
	}
	if c.maxRetries == 0 {
		c.maxRetries = 5
	}
	if c.retryBaseDelay == 0 {
		c.retryBaseDelay = time.Second
	}
	if c.pollInterval == 0 {
		c.pollInterval = time.Second
	}
	return c
}

// RepoEndpoint returns the repository service base URL.
func (c *Client) RepoEndpoint() string { return c.baseURL }

// lock serializes read-modify-write cycles on one Synapse object (such as an
// ACL) within this provider process, so parallel resources do not race on its
// etag. It returns the unlock function.
func (c *Client) lock(key string) func() {
	c.locksMu.Lock()
	m, ok := c.locks[key]
	if !ok {
		m = &sync.Mutex{}
		c.locks[key] = m
	}
	c.locksMu.Unlock()
	m.Lock()
	return m.Unlock
}

// APIError is returned when the Synapse API responds with an error status.
type APIError struct {
	StatusCode int
	Method     string
	Path       string
	Reason     string
}

func (e *APIError) Error() string {
	reason := e.Reason
	if reason == "" {
		reason = http.StatusText(e.StatusCode)
	}
	return fmt.Sprintf("synapse API error %d on %s %s: %s", e.StatusCode, e.Method, e.Path, reason)
}

// NotFoundError is returned when the Synapse API responds with 404.
type NotFoundError struct {
	ID     string
	Reason string
}

func (e *NotFoundError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("synapse object %q not found: %s", e.ID, e.Reason)
	}
	return fmt.Sprintf("synapse object %q not found", e.ID)
}

// IsNotFound reports whether err is a NotFoundError.
func IsNotFound(err error) bool {
	var e *NotFoundError
	return errors.As(err, &e)
}

// ForbiddenError is returned when the Synapse API responds with 403.
type ForbiddenError struct {
	Reason string
}

func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("synapse forbidden: %s", e.Reason)
}

// IsForbidden reports whether err is a ForbiddenError.
func IsForbidden(err error) bool {
	var e *ForbiddenError
	return errors.As(err, &e)
}

// IsStatus reports whether err is an APIError with the given status code.
func IsStatus(err error, status int) bool {
	var e *APIError
	return errors.As(err, &e) && e.StatusCode == status
}

// do executes a request against the repository service.
// body is JSON-marshaled if non-nil; out is JSON-unmarshaled from the response if non-nil.
func (c *Client) do(ctx context.Context, method string, path apiPath, body, out interface{}) error {
	_, err := c.request(ctx, method, c.baseURL, path, body, out)
	return err
}

// doFile executes a request against the file service.
func (c *Client) doFile(ctx context.Context, method string, path apiPath, body, out interface{}) error {
	_, err := c.request(ctx, method, c.fileURL, path, body, out)
	return err
}

// retryable reports whether a response is worth retrying. A throttled request
// (429) was not processed, so any method can be retried. Gateway errors may
// come after the server did the work, so only idempotent methods are retried
// on them: retrying a POST could create a duplicate.
func retryable(method string, status int) bool {
	switch status {
	case http.StatusTooManyRequests:
		return true
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return method != http.MethodPost
	}
	return false
}

// retryableError reports whether a request that failed without a response is
// worth retrying. If no connection was made, nothing was sent, so any method
// can be retried. A connection that drops mid-request may do so after the
// server did the work, so then, as with gateway errors, POST is not retried.
// Timeouts are not retried either: each attempt could take minutes.
func retryableError(ctx context.Context, method string, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return false
	}
	return method != http.MethodPost
}

// request executes an authenticated request and returns the HTTP status.
// Throttled and unavailable responses, and dropped connections, are retried
// with exponential backoff. A path that failed its checks is not sent.
func (c *Client) request(ctx context.Context, method, base string, p apiPath, body, out interface{}) (int, error) {
	if err := p.check(); err != nil {
		return 0, fmt.Errorf("refusing to send %s request: %w", method, err)
	}
	path := p.String()
	var payload []byte
	if body != nil {
		if raw, ok := body.(json.RawMessage); ok {
			payload = raw
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				return 0, fmt.Errorf("marshaling request body: %w", err)
			}
			payload = b
		}
	}

	delay := c.retryBaseDelay
	backoff := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
		return nil
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(payload))
		if err != nil {
			return 0, fmt.Errorf("creating request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.authToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if attempt < c.maxRetries && retryableError(ctx, method, err) {
				if backoff() == nil {
					continue
				}
			}
			return 0, fmt.Errorf("executing %s %s: %w", method, path, err)
		}
		respBody, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			if attempt < c.maxRetries && retryableError(ctx, method, readErr) {
				if backoff() == nil {
					continue
				}
			}
			return resp.StatusCode, fmt.Errorf("reading response of %s %s: %w", method, path, readErr)
		}

		if retryable(method, resp.StatusCode) && attempt < c.maxRetries {
			if err := backoff(); err != nil {
				return resp.StatusCode, err
			}
			continue
		}

		if resp.StatusCode >= 400 {
			return resp.StatusCode, apiError(resp.StatusCode, method, path, respBody)
		}
		if out != nil && len(bytes.TrimSpace(respBody)) > 0 {
			if raw, ok := out.(*json.RawMessage); ok {
				*raw = append((*raw)[:0], respBody...)
				return resp.StatusCode, nil
			}
			if err := json.Unmarshal(respBody, out); err != nil {
				return resp.StatusCode, fmt.Errorf("decoding response of %s %s: %w", method, path, err)
			}
		}
		return resp.StatusCode, nil
	}
}

func apiError(status int, method, path string, body []byte) error {
	var apiErr struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &apiErr)
	switch status {
	case http.StatusNotFound:
		return &NotFoundError{ID: path, Reason: apiErr.Reason}
	case http.StatusForbidden:
		return &ForbiddenError{Reason: apiErr.Reason}
	}
	return &APIError{StatusCode: status, Method: method, Path: path, Reason: apiErr.Reason}
}

// FlexString decodes a JSON string or number into a string. Some Synapse IDs
// are documented as strings but sent as numbers, or the other way round.
type FlexString string

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexString) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*f = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = FlexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("expected a string or number, got %s", b)
	}
	*f = FlexString(n.String())
	return nil
}

// String returns the value as a string.
func (f FlexString) String() string { return string(f) }
