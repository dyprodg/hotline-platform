package wallboard

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Accounts kept by crm-service. wallboard-api owns the login: it checks its
// users file first and asks crm-service only when that fails. A session of
// a CRM account is checked against crm-service on every request, through a
// short cache so a page with fifty assets costs one lookup.
const (
	crmAuthTimeout = 4 * time.Second
	// crmStatusFresh is how long a lookup is trusted: a deactivated account
	// or a reset password ends its sessions within this time.
	crmStatusFresh = 10 * time.Second
	// crmStatusStale is how long the last good answer stands in while
	// crm-service does not answer, so a restart there signs nobody out.
	crmStatusStale = 2 * time.Minute
	crmStatusMax   = 2000 // accounts cached
	crmAuthMaxBody = 4 << 10
)

type crmStatus struct {
	api.AuthUserStatus
	at time.Time
}

// crmAuth talks to crm-service's internal account routes. The address comes
// from the configuration, never from a request.
type crmAuth struct {
	base   string
	client *http.Client
	now    func() time.Time

	mu    sync.Mutex
	cache map[string]crmStatus
}

func newCRMAuth(addr string) *crmAuth {
	if addr == "" {
		return nil
	}
	return &crmAuth{
		base:   (&url.URL{Scheme: "http", Host: addr}).String(),
		client: &http.Client{Timeout: crmAuthTimeout},
		now:    time.Now,
		cache:  map[string]crmStatus{},
	}
}

// call sends one request and decodes a small JSON answer.
func (c *crmAuth) call(ctx context.Context, method, path string, in, out any) bool {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return false
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return false
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(io.LimitReader(resp.Body, crmAuthMaxBody)).Decode(out) == nil
}

// verify asks crm-service to check a login. ok is false when crm-service
// did not answer.
func (c *crmAuth) verify(ctx context.Context, username, password string) (res api.AuthVerifyResult, ok bool) {
	ok = c.call(ctx, http.MethodPost, "/v1/internal/auth/verify", api.AuthVerifyRequest{Username: username, Password: password}, &res)
	if ok && res.OK {
		c.forget(res.Username)
	}
	return res, ok
}

func (c *crmAuth) forget(username string) {
	c.mu.Lock()
	delete(c.cache, username)
	c.mu.Unlock()
}

// status tells whether an account may still hold a session. ok is false
// when nothing is known: crm-service does not answer and no recent answer
// is cached.
func (c *crmAuth) status(ctx context.Context, username string) (api.AuthUserStatus, bool) {
	now := c.now()
	c.mu.Lock()
	cached, hit := c.cache[username]
	c.mu.Unlock()
	if hit && now.Sub(cached.at) < crmStatusFresh {
		return cached.AuthUserStatus, true
	}
	var st api.AuthUserStatus
	if !c.call(ctx, http.MethodGet, "/v1/internal/auth/user/"+url.PathEscape(username), nil, &st) {
		if hit && now.Sub(cached.at) < crmStatusStale {
			return cached.AuthUserStatus, true
		}
		return api.AuthUserStatus{}, false
	}
	c.mu.Lock()
	if len(c.cache) >= crmStatusMax {
		clear(c.cache)
	}
	c.cache[username] = crmStatus{AuthUserStatus: st, at: now}
	c.mu.Unlock()
	return st, true
}
