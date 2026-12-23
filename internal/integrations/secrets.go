package integrations

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// AuthType identifies the authentication scheme applied by an auth profile.
type AuthType string

// Supported authentication profile types.
const (
	AuthNone                    AuthType = "none"
	AuthBearer                  AuthType = "bearer"
	AuthAPIKey                  AuthType = "api_key"
	AuthBasic                   AuthType = "basic"
	AuthOAuth2ClientCredentials AuthType = "oauth2_client_credentials" //nolint:gosec // G101: an auth type name, not a credential
	AuthHMAC                    AuthType = "hmac"
)

// AuthBackend identifies where an auth profile's secret is sourced from.
type AuthBackend string

// Supported secret backends.
const (
	AuthBackendMemory AuthBackend = "memory"
	AuthBackendEnv    AuthBackend = "env"
)

// AuthProfile describes a write-only authentication profile safe for JSON
// serialization and API responses. Raw secrets are never stored on this struct;
// only a SHA-256 fingerprint is exposed.
type AuthProfile struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Type        AuthType    `json:"type"`
	Backend     AuthBackend `json:"backend"`
	HeaderName  string      `json:"header_name,omitempty"`
	Username    string      `json:"username,omitempty"`
	Fingerprint string      `json:"fingerprint"`
	Version     int         `json:"version"`
}

// AuthProfileInput carries a write-only secret when creating or rotating an
// auth profile. Its String and GoString methods intentionally mask the secret.
type AuthProfileInput struct {
	ID         string
	Name       string
	Type       AuthType
	Backend    AuthBackend
	HeaderName string
	Username   string
	Secret     string
}

// String prevents accidental secret leakage via fmt formatting.
func (AuthProfileInput) String() string { return "AuthProfileInput{<redacted>}" }

// GoString prevents accidental secret leakage via %#v formatting.
func (AuthProfileInput) GoString() string { return "AuthProfileInput{<redacted>}" }

// Fingerprint returns a short non-reversible SHA-256 fingerprint of secret.
// Empty secrets return an empty string.
func Fingerprint(secret string) string {
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	return "sha256:" + hex.EncodeToString(sum[:6])
}

type secretEntry struct {
	profile AuthProfile
	secret  string
}

// SecretStore holds write-only auth profiles in memory. Exported methods only
// ever return AuthProfile metadata and fingerprints, never raw secret values.
type SecretStore struct {
	mu      sync.RWMutex
	entries map[string]secretEntry
}

// NewSecretStore creates an empty in-memory secret store.
func NewSecretStore() *SecretStore {
	return &SecretStore{
		entries: make(map[string]secretEntry),
	}
}

// Put stores or updates an auth profile and returns its redacted view.
func (s *SecretStore) Put(in AuthProfileInput) (AuthProfile, error) {
	if strings.TrimSpace(in.ID) == "" {
		return AuthProfile{}, errors.New("integrations: auth profile id required")
	}
	if in.Type == "" {
		in.Type = AuthNone
	}
	if in.Backend == "" {
		in.Backend = AuthBackendMemory
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	version := 1
	if existing, ok := s.entries[in.ID]; ok {
		version = existing.profile.Version + 1
	}

	prof := AuthProfile{
		ID:          in.ID,
		Name:        in.Name,
		Type:        in.Type,
		Backend:     in.Backend,
		HeaderName:  in.HeaderName,
		Username:    in.Username,
		Fingerprint: Fingerprint(in.Secret),
		Version:     version,
	}
	s.entries[in.ID] = secretEntry{
		profile: prof,
		secret:  in.Secret,
	}
	return prof, nil
}

// Get returns the redacted metadata for an auth profile.
func (s *SecretStore) Get(id string) (AuthProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	e, ok := s.entries[id]
	if !ok {
		return AuthProfile{}, false
	}
	return e.profile, true
}

// List returns all auth profile views sorted by ID.
func (s *SecretStore) List() []AuthProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]AuthProfile, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.profile)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Delete removes an auth profile from the store.
func (s *SecretStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, id)
}

// Rotate replaces the secret for an existing auth profile and increments its version.
func (s *SecretStore) Rotate(id, newSecret string) (AuthProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[id]
	if !ok {
		return AuthProfile{}, errors.New("integrations: auth profile not found")
	}
	e.secret = newSecret
	e.profile.Fingerprint = Fingerprint(newSecret)
	e.profile.Version++
	s.entries[id] = e
	return e.profile, nil
}

// apply attaches authentication headers to req without exposing the secret to callers.
func (s *SecretStore) apply(id string, req *http.Request) error {
	if id == "" {
		return nil
	}
	s.mu.RLock()
	e, ok := s.entries[id]
	s.mu.RUnlock()
	if !ok {
		return errors.New("integrations: auth profile not found")
	}

	switch e.profile.Type {
	case AuthNone:
		return nil
	case AuthBearer, AuthOAuth2ClientCredentials:
		if e.secret != "" {
			req.Header.Set("Authorization", "Bearer "+e.secret)
		}
	case AuthAPIKey:
		hdr := e.profile.HeaderName
		if hdr == "" {
			hdr = "X-Api-Key"
		}
		if err := validateHeaderValue(hdr, e.secret); err != nil {
			return err
		}
		req.Header.Set(hdr, e.secret)
	case AuthBasic:
		creds := base64.StdEncoding.EncodeToString([]byte(e.profile.Username + ":" + e.secret))
		req.Header.Set("Authorization", "Basic "+creds)
	case AuthHMAC:
		if e.secret != "" {
			req.Header.Set("X-Hotline-Signature", SignWebhookPayload(e.secret, 0, nil))
		}
	default:
		return errors.New("integrations: unsupported auth type")
	}
	return nil
}

const redactedValue = "[REDACTED]"

var sensitiveHeaderNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"x-api-key":           true,
	"x-hotline-signature": true,
	"cookie":              true,
	"set-cookie":          true,
}

func isSensitiveKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if sensitiveHeaderNames[lk] {
		return true
	}
	for _, needle := range []string{"secret", "token", "password", "passwd", "api_key", "apikey", "authorization", "private_key"} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

// RedactHeaders returns a copy of h with sensitive header values replaced by [REDACTED].
func RedactHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if isSensitiveKey(k) {
			out[k] = redactedValue
			continue
		}
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

// RedactMap recursively copies m while replacing values of sensitive keys with [REDACTED].
func RedactMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if isSensitiveKey(k) {
			out[k] = redactedValue
			continue
		}
		out[k] = redactAny(v)
	}
	return out
}

func redactAny(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return RedactMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = redactAny(item)
		}
		return cp
	default:
		return v
	}
}
