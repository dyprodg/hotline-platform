package wallboard

import (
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
			h := pr.Out.Header
			h.Del("Cookie")
			h.Del("Authorization")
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
			s.log.Warn("crm service unreachable", "err", err)
			jsonError(w, http.StatusBadGateway, "crm service unavailable")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, crmPrefix)
		if r.URL.RawPath != "" || rest == "/" || path.Clean(rest) != rest {
			jsonError(w, http.StatusBadRequest, "invalid path")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, crmMaxBody)
		proxy.ServeHTTP(w, r)
	})
}
