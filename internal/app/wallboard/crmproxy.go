package wallboard

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/edu"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const (
	crmPrefix  = "/api/v1/crm"
	crmMaxBody = 64 << 10
	// eduMaxBody is for whole training packs (edu.MaxPackBytes).
	eduMaxBody    = edu.MaxPackBytes
	userHeader    = "X-Hotline-User"
	personaHeader = "X-Hotline-Persona"
	// roleHeader carries the platform role of the signed-in account and
	// effectiveRoleHeader the role it acts in; crm-service trusts both.
	roleHeader          = "X-Hotline-Role"
	effectiveRoleHeader = "X-Hotline-Effective-Role"
	// viewAsHeader lets an administrator see the dashboard as another role.
	// It is read from the browser and never forwarded.
	viewAsHeader = "X-Hotline-View-As"
	// bootstrapHeader tells crm-service the names of the users file, so its
	// account list shows them and nobody creates an account of that name.
	bootstrapHeader = "X-Hotline-Bootstrap-Users"
	// crmInternal is crm-service's own corner (login checks); never proxied.
	crmInternal = "/internal"
)

// personaID is the shape of an agent id; anything else is dropped.
var personaID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// roles returns the platform role of a request and the role it acts in.
// Without a login (local and browser-test stacks) every visitor is an
// administrator; crm-service still keeps anonymous visitors read-only
// unless public writes are on. Only an administrator may act as another
// role, by sending X-Hotline-View-As.
func (s *Service) roles(r *http.Request) (role, effective api.PlatformRole) {
	role = RoleFrom(r.Context())
	if s.auth == nil {
		role = api.PlatformRoleAdmin
	}
	if !api.ValidPlatformRole(string(role)) {
		// Cannot happen behind the login; never hand out more than the least.
		role = api.PlatformRoleAgentL1
	}
	effective = role
	if as := r.Header.Get(viewAsHeader); role == api.PlatformRoleAdmin && api.ValidPlatformRole(as) {
		effective = api.PlatformRole(as)
	}
	return role, effective
}

// crmProxy forwards /api/v1/crm/* to crm-service's internal API at /v1/*.
// The target comes from the configuration, never from the request. Inbound
// credentials and X-Hotline-* headers are dropped; the proxy sets
// X-Hotline-User (the signed-in user, or "anonymous"), X-Hotline-Role and
// X-Hotline-Effective-Role, and passes a well-formed X-Hotline-Persona. The
// persona is a simulation, not authorisation
// (docs/adr/0008-telco-crm-mcp.md); the role is authorisation.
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
			role, effective := s.roles(pr.In)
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
			h.Set(roleHeader, string(role))
			h.Set(effectiveRoleHeader, string(effective))
			if personaID.MatchString(persona) {
				h.Set(personaHeader, persona)
			}
			if s.auth != nil && strings.HasPrefix(pr.Out.URL.Path, "/v1/users") {
				h.Set(bootstrapHeader, strings.Join(s.auth.bootstrapUsers(), ","))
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
		if rest := strings.TrimPrefix(r.URL.Path, crmPrefix); staffBlocked(rest) {
			jsonError(w, http.StatusNotFound, "not found")
			return
		}
		limit := int64(crmMaxBody)
		if strings.HasPrefix(r.URL.Path, crmPrefix+"/edu/packs") {
			limit = eduMaxBody
		}
		if r.ContentLength > limit {
			jsonError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		proxy.ServeHTTP(w, r)
	})
}

// staffBlocked lists crm-service's corners the staff proxy never reaches:
// its own login checks, and the shop and customer routes, which have their
// own proxy, limits and trust header (customer_auth.go).
func staffBlocked(rest string) bool {
	for _, p := range []string{crmInternal, "/shop", "/customer-portal"} {
		if rest == p || strings.HasPrefix(rest, p+"/") {
			return true
		}
	}
	return false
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
