package crm

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco"
)

// tokenStore holds the accepted MCP bearer tokens as SHA-256 hashes, one
// line "agent-id:sha256-hex" each, from a file that is read again every
// 30 s (and on an unknown token, at most every 2 s). Rotation adds the new
// line, moves the client over, then removes the old line (ADR 0004): both
// tokens work in between, so no call fails.
type tokenStore struct {
	path    string
	log     *slog.Logger
	mu      sync.RWMutex
	entries []tokenEntry
	lastTry time.Time
	eng     *telco.Engine
}

type tokenEntry struct {
	agent string
	hash  []byte
}

// onDemandReload is the shortest interval between reloads caused by an
// unknown token.
const onDemandReload = 2 * time.Second

func newTokenStore(path string, log *slog.Logger) *tokenStore {
	return &tokenStore{path: path, log: log}
}

// HashToken returns the line a token file holds for a token.
func HashToken(agent, token string) string {
	sum := sha256.Sum256([]byte(token))
	return agent + ":" + hex.EncodeToString(sum[:])
}

// reload reads the file. A missing file means no token is accepted; a
// malformed line is skipped and logged without its content.
func (t *tokenStore) reload(eng *telco.Engine) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.eng = eng
	t.lastTry = time.Now()
	if t.path == "" {
		t.entries = nil
		return
	}
	data, err := os.ReadFile(t.path)
	if err != nil {
		if !os.IsNotExist(err) {
			t.log.Warn("mcp tokens unreadable", "err", err)
		}
		t.entries = nil
		return
	}
	var entries []tokenEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		agent, hexHash, ok := strings.Cut(text, ":")
		hash, err := hex.DecodeString(strings.TrimSpace(hexHash))
		agent = strings.TrimSpace(agent)
		if !ok || err != nil || len(hash) != sha256.Size {
			t.log.Warn("mcp tokens: malformed line skipped", "line", line)
			continue
		}
		if _, known := eng.Agent(agent); !known {
			t.log.Warn("mcp tokens: unknown agent skipped", "line", line)
			continue
		}
		entries = append(entries, tokenEntry{agent: agent, hash: hash})
	}
	t.entries = entries
}

func (t *tokenStore) count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.entries)
}

// authenticate maps an Authorization header to an agent id. Every entry is
// compared in constant time, whether or not an earlier one matched.
func (t *tokenStore) authenticate(header string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(token) < 16 || len(token) > 512 {
		return "", false
	}
	sum := sha256.Sum256([]byte(token))
	if agent, ok := t.match(sum[:]); ok {
		return agent, true
	}
	t.mu.RLock()
	stale := time.Since(t.lastTry) > onDemandReload && t.eng != nil
	eng := t.eng
	t.mu.RUnlock()
	if stale {
		t.reload(eng)
		return t.match(sum[:])
	}
	return "", false
}

func (t *tokenStore) match(sum []byte) (string, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	agent := ""
	for _, e := range t.entries {
		if subtle.ConstantTimeCompare(sum, e.hash) == 1 {
			agent = e.agent
		}
	}
	return agent, agent != ""
}
