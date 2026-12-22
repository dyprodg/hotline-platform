package wallboard

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const (
	crmPrefix     = "/api/v1/crm"
	crmMaxBody    = 64 << 10
	userHeader    = "X-Hotline-User"
	personaHeader = "X-Hotline-Persona"
)

// personaID is the shape of an agent id; anything else is dropped.
var personaID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// crmProxy forwards /api/v1/crm/* to crm-service's internal API at /v1/*.
// The target comes from the configuration, never from the request. Inbound
// credentials and X-Hotline-* headers are dropped; the proxy sets
// X-Hotline-User (the signed-in user, or "anonymous") and passes a
// well-formed X-Hotline-Persona. The persona is a simulation, not
// authorisation (docs/adr/0008-telco-crm-mcp.md).
func (s *Service) crmProxy() http.Handler {
	if s.cfg.CRMAddr == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			jsonError(w, http.StatusServiceUnavailable, "crm service not configured")
		})
	}
	target := &url.URL{Scheme: "http", Host: s.cfg.CRMAddr}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			persona := pr.In.Header.Get(personaHeader)
			pr.SetURL(target)
			pr.Out.URL.Path = "/v1" + strings.TrimPrefix(pr.In.URL.Path, crmPrefix)
			pr.Out.URL.RawPath = ""
			// Keep the browser's Host so crm-service's cross-origin check
			// compares the Origin against the site the browser talked to.
			pr.Out.Host = pr.In.Host
			h := pr.Out.Header
			h.Del("Cookie")
			h.Del("Authorization")
			h.Del("Proxy-Authorization")
			for k := range h {
				if strings.HasPrefix(k, "X-Hotline-") {
					h.Del(k)
				}
			}
			user := UserFrom(pr.In.Context())
			if user == "" {
				user = "anonymous"
			}
			h.Set(userHeader, user)
			if personaID.MatchString(persona) {
				h.Set(personaHeader, persona)
			}
		},
		// Server-sent events must not wait in a buffer.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			s.log.Warn("crm service unreachable", "err", err)
			jsonError(w, http.StatusBadGateway, "crm service unavailable")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cleanCRMPath(r.URL) {
			jsonError(w, http.StatusBadRequest, "invalid path")
			return
		}
		if r.ContentLength > crmMaxBody {
			jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, crmMaxBody)
		proxy.ServeHTTP(w, r)
	})
}

// cleanCRMPath accepts only plain, canonical paths below the prefix: no
// dot segments, no empty segments, no trailing slash, no percent-encoded
// characters in the path (an encoded slash or backslash could change what
// crm-service's router sees) and no backslash.
func cleanCRMPath(u *url.URL) bool {
	rest, ok := strings.CutPrefix(u.Path, crmPrefix)
	if !ok || u.RawPath != "" || !strings.HasPrefix(rest, "/") || rest == "/" || path.Clean(rest) != rest {
		return false
	}
	if strings.ContainsAny(rest, `\%`) || strings.Contains(u.EscapedPath(), "%") {
		return false
	}
	for seg := range strings.SplitSeq(rest[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
