package mailbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("mailbox relay is unreachable")

func IsUnavailable(err error) bool { return errors.Is(err, ErrUnavailable) }

type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("mailbox relay answered %d: %s", e.Status, e.Body)
}

type Entry struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
	Time int64  `json:"time"`
}

type Client struct {
	BaseURL  string
	Priv     ed25519.PrivateKey
	HTTP     *http.Client
	fallback string
	external *http.Client

	mu          sync.Mutex
	offset      time.Duration
	offsetAt    time.Time
	backupUntil time.Time
}

func NewClient(baseURL string, priv ed25519.PrivateKey) *Client {
	return NewTunnelClient(baseURL, priv, (&net.Dialer{Timeout: 4 * time.Second}).DialContext)
}

func NewTunnelClient(baseURL string, priv ed25519.PrivateKey, dial func(context.Context, string, string) (net.Conn, error)) *Client {
	return &Client{
		BaseURL: baseURL,
		Priv:    priv,
		HTTP: &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				connect, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				return dial(connect, network, addr)
			},
			ResponseHeaderTimeout: 60 * time.Second,
		}},
	}
}

func noRedirect(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
func ValidateHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return errors.New("expected an HTTPS origin")
	}
	return nil
}
func (c *Client) SetFallback(raw string) error {
	if err := ValidateHTTPS(raw); err != nil {
		return err
	}
	c.fallback = strings.TrimRight(raw, "/")
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 60 * time.Second, IdleConnTimeout: 90 * time.Second}
	c.external = &http.Client{CheckRedirect: noRedirect, Timeout: 5 * time.Minute, Transport: transport}
	return nil
}

func (c *Client) Addr() string { return Addr(c.Priv.Public().(ed25519.PublicKey)) }

func (c *Client) do(ctx context.Context, method, path string, body []byte, signed bool) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
	if err != nil {
		return nil, err
	}
	if signed {
		now, err := c.serverNow(ctx)
		if err != nil {
			return nil, err
		}
		SignHTTP(req, c.Priv, now, body)
	}
	var resp *http.Response
	useBackup := c.UsingBackup()
	if !useBackup {
		resp, err = c.HTTP.Do(req)
	}
	if (useBackup || err != nil) && c.external != nil && ctx.Err() == nil {
		fallback, buildErr := http.NewRequestWithContext(ctx, method, c.fallback+path, bytes.NewReader(body))
		if buildErr != nil {
			return nil, buildErr
		}
		if signed {
			c.mu.Lock()
			now := time.Now().Add(c.offset).Unix()
			c.mu.Unlock()
			SignHTTP(fallback, c.Priv, now, body)
		}
		resp, err = c.external.Do(fallback)
		if useBackup && err != nil && ctx.Err() == nil {
			c.mu.Lock()
			c.backupUntil = time.Time{}
			c.mu.Unlock()
			resp, err = c.HTTP.Do(req)
		} else if !useBackup && err == nil && resp.StatusCode < 300 {
			c.mu.Lock()
			c.backupUntil = time.Now().Add(45 * time.Second)
			c.mu.Unlock()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxEnvelope+4096))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if resp.StatusCode >= 300 {
		return nil, &HTTPError{Status: resp.StatusCode, Body: string(bytes.TrimSpace(data))}
	}
	return data, nil
}

func (c *Client) UsingBackup() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.external != nil && time.Now().Before(c.backupUntil)
}

func (c *Client) ServerTime(ctx context.Context) (int64, error) {
	data, err := c.do(ctx, http.MethodGet, "/v1/time", nil, false)
	if err != nil {
		return 0, err
	}
	var r struct {
		Now int64 `json:"now"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Now == 0 {
		return 0, errors.New("bad time answer")
	}
	return r.Now, nil
}

func (c *Client) serverNow(ctx context.Context) (int64, error) {
	c.mu.Lock()
	fresh := !c.offsetAt.IsZero() && time.Since(c.offsetAt) < 10*time.Minute
	off := c.offset
	c.mu.Unlock()
	if !fresh {
		t, err := c.ServerTime(ctx)
		if err != nil {
			return 0, err
		}
		off = time.Unix(t, 0).Sub(time.Now())
		c.mu.Lock()
		c.offset, c.offsetAt = off, time.Now()
		c.mu.Unlock()
	}
	return time.Now().Add(off).Unix(), nil
}

func (c *Client) Put(ctx context.Context, mailboxAddr, id string, envelope []byte) error {
	if !ValidAddr(mailboxAddr) || !ValidID(id) {
		return errors.New("bad mailbox address or id")
	}
	_, err := c.do(ctx, http.MethodPut, "/v1/box/"+mailboxAddr+"/"+id, envelope, true)
	return err
}

func (c *Client) List(ctx context.Context) ([]Entry, error) {
	data, err := c.do(ctx, http.MethodGet, "/v1/box/"+c.Addr(), nil, true)
	if err != nil {
		return nil, err
	}
	var out []Entry
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) Get(ctx context.Context, id string) ([]byte, error) {
	if !ValidID(id) {
		return nil, errors.New("bad id")
	}
	return c.do(ctx, http.MethodGet, "/v1/box/"+c.Addr()+"/"+id, nil, true)
}

func (c *Client) Delete(ctx context.Context, id string) error {
	if !ValidID(id) {
		return errors.New("bad id")
	}
	_, err := c.do(ctx, http.MethodDelete, "/v1/box/"+c.Addr()+"/"+id, nil, true)
	return err
}
