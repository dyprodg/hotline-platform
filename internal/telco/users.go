package telco

import (
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Accounts of the dashboard. crm-service keeps them in the journaled state;
// wallboard-api asks it to check a login and to confirm that a session is
// still good. The accounts of wallboard-api's own users file (the bootstrap
// administrators) are not stored here: their names are only reserved.

var (
	userNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)
	emailPattern    = regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,120}$`)
)

const maxUsers = 200

type userPayload struct {
	meta
	User *User `json:"user"`
}

type userPatchPayload struct {
	meta
	Username string        `json:"username"`
	Patch    api.UserPatch `json:"patch"`
}

type userPasswordPayload struct {
	meta
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash"`
}

type userDeletePayload struct {
	meta
	Username string `json:"username"`
}

// decoyHash is verified when an account does not exist or has no password,
// so an answer takes as long as one for a real account.
var decoyHash = sync.OnceValue(func() string {
	h, err := HashPassword("decoy-password-for-timing")
	if err != nil {
		return ""
	}
	return h
})

func checkPassword(password string) error {
	if n := len([]rune(password)); n < api.MinPasswordLength || len(password) > MaxPasswordLength {
		return errf(api.ErrBadRequest, "a password needs 10 to 128 characters")
	}
	return nil
}

func cleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !emailPattern.MatchString(s) {
		return "", errf(api.ErrBadRequest, "email is not an address")
	}
	return s, nil
}

// Users lists the accounts, in the order they were created.
func (e *Engine) Users() []api.UserAccount {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]api.UserAccount, 0, len(e.st.Users))
	for _, u := range e.st.Users {
		out = append(out, u.UserAccount)
	}
	return out
}

func (e *Engine) userFor(name string) (*User, error) {
	u := e.st.user(strings.ToLower(strings.TrimSpace(name)))
	if u == nil {
		return nil, errf(api.ErrNotFound, "account not found")
	}
	return u, nil
}

// CreateUser adds an account with a password. reserved lists names that are
// taken elsewhere (the bootstrap administrators).
func (e *Engine) CreateUser(c Caller, req api.UserCreateRequest, reserved []string) (api.UserAccount, error) {
	name := strings.ToLower(strings.TrimSpace(req.Username))
	if !userNamePattern.MatchString(name) {
		return api.UserAccount{}, errf(api.ErrBadRequest, "username needs 3 to 32 characters: a-z, 0-9, dot, dash or underscore")
	}
	if !api.ValidPlatformRole(string(req.Role)) {
		return api.UserAccount{}, errf(api.ErrBadRequest, "unknown role")
	}
	if err := checkPassword(req.Password); err != nil {
		return api.UserAccount{}, err
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		return api.UserAccount{}, err
	}
	display := clean(req.DisplayName, 80)
	if display == "" {
		display = name
	}
	// Hashing takes a while; do it before the engine is locked.
	hash, err := HashPassword(req.Password)
	if err != nil {
		return api.UserAccount{}, errf(api.ErrInternal, "the password could not be hashed")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return api.UserAccount{}, err
	}
	if e.st.user(name) != nil || slices.ContainsFunc(reserved, func(r string) bool { return strings.EqualFold(r, name) }) {
		return api.UserAccount{}, errf(api.ErrConflict, "this username is taken")
	}
	if len(e.st.Users) >= maxUsers {
		return api.UserAccount{}, errf(api.ErrConflict, "the account limit is reached")
	}
	agent := strings.TrimSpace(req.AgentID)
	if agent != "" && e.st.agent(agent) == nil {
		return api.UserAccount{}, errf(api.ErrBadRequest, "unknown agent profile")
	}
	u := &User{PasswordHash: hash, UserAccount: api.UserAccount{
		Username: name, DisplayName: display, Email: email, Role: req.Role, Active: true, AgentID: agent,
		CreatedAt: ts(now), UpdatedAt: ts(now), Source: api.UserSourceCRM, HasPassword: true,
	}}
	if _, err := e.write(c, now, api.EventUserCreated, userPayload{meta: metaOf(c), User: u}); err != nil {
		return api.UserAccount{}, err
	}
	e.publish(now, api.EventUserCreated, c, "", "", api.EdgeCRMAudit, false)
	return u.UserAccount, nil
}

// UpdateUser changes the name, e-mail address, role, linked agent profile
// or the active flag of an account.
func (e *Engine) UpdateUser(c Caller, username string, patch api.UserPatch) (api.UserAccount, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return api.UserAccount{}, err
	}
	u, err := e.userFor(username)
	if err != nil {
		return api.UserAccount{}, err
	}
	if patch == (api.UserPatch{}) {
		return api.UserAccount{}, errf(api.ErrBadRequest, "nothing to change")
	}
	if patch.DisplayName != nil {
		display := clean(*patch.DisplayName, 80)
		if display == "" {
			return api.UserAccount{}, errf(api.ErrBadRequest, "display_name cannot be empty")
		}
		patch.DisplayName = &display
	}
	if patch.Email != nil {
		email, err := cleanEmail(*patch.Email)
		if err != nil {
			return api.UserAccount{}, err
		}
		patch.Email = &email
	}
	if patch.Role != nil && !api.ValidPlatformRole(string(*patch.Role)) {
		return api.UserAccount{}, errf(api.ErrBadRequest, "unknown role")
	}
	if patch.AgentID != nil {
		agent := strings.TrimSpace(*patch.AgentID)
		if agent != "" && e.st.agent(agent) == nil {
			return api.UserAccount{}, errf(api.ErrBadRequest, "unknown agent profile")
		}
		patch.AgentID = &agent
	}
	if c.User == u.Username && ((patch.Active != nil && !*patch.Active) || (patch.Role != nil && *patch.Role != u.Role)) {
		return api.UserAccount{}, errf(api.ErrConflict, "you cannot deactivate your own account or change your own role")
	}
	if _, err := e.write(c, now, api.EventUserUpdated, userPatchPayload{meta: metaOf(c), Username: u.Username, Patch: patch}); err != nil {
		return api.UserAccount{}, err
	}
	e.publish(now, api.EventUserUpdated, c, "", "", api.EdgeCRMAudit, false)
	return u.UserAccount, nil
}

// ResetPassword sets a new password. Every session of the account ends,
// because its tag changes.
func (e *Engine) ResetPassword(c Caller, username, password string) (api.UserAccount, error) {
	if err := checkPassword(password); err != nil {
		return api.UserAccount{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return api.UserAccount{}, errf(api.ErrInternal, "the password could not be hashed")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return api.UserAccount{}, err
	}
	u, err := e.userFor(username)
	if err != nil {
		return api.UserAccount{}, err
	}
	if _, err := e.write(c, now, api.EventUserPasswordReset, userPasswordPayload{meta: metaOf(c), Username: u.Username, PasswordHash: hash}); err != nil {
		return api.UserAccount{}, err
	}
	e.publish(now, api.EventUserPasswordReset, c, "", "", api.EdgeCRMAudit, false)
	return u.UserAccount, nil
}

// DeleteUser removes an account. Nobody removes their own.
func (e *Engine) DeleteUser(c Caller, username string) (api.UserAccount, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return api.UserAccount{}, err
	}
	u, err := e.userFor(username)
	if err != nil {
		return api.UserAccount{}, err
	}
	if c.User == u.Username {
		return api.UserAccount{}, errf(api.ErrConflict, "you cannot delete your own account")
	}
	gone := u.UserAccount
	gone.Active = false
	if _, err := e.write(c, now, api.EventUserDeleted, userDeletePayload{meta: metaOf(c), Username: u.Username}); err != nil {
		return api.UserAccount{}, err
	}
	e.publish(now, api.EventUserDeleted, c, "", "", api.EdgeCRMAudit, false)
	return gone, nil
}

// VerifyLogin checks a username and password. Exactly one Argon2id hash is
// computed whether or not the account exists, is active or has a password,
// so the answer time tells nothing.
func (e *Engine) VerifyLogin(username, password string) api.AuthVerifyResult {
	name := strings.ToLower(strings.TrimSpace(username))
	e.mu.Lock()
	var acc api.UserAccount
	hash := ""
	if u := e.st.user(name); u != nil {
		acc, hash = u.UserAccount, u.PasswordHash
	}
	e.mu.Unlock()
	usable := hash != "" && acc.Active
	if !usable {
		hash = decoyHash()
	}
	if len(password) > MaxPasswordLength {
		password = password[:MaxPasswordLength]
		usable = false
	}
	if !VerifyPassword(hash, password) || !usable {
		return api.AuthVerifyResult{}
	}
	return api.AuthVerifyResult{OK: true, Username: acc.Username, Role: acc.Role, DisplayName: acc.DisplayName, Tag: PasswordTag(hash)}
}

// UserStatus tells whether an account exists and is active, with the tag a
// session must carry.
func (e *Engine) UserStatus(username string) api.AuthUserStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	u := e.st.user(strings.ToLower(strings.TrimSpace(username)))
	if u == nil {
		return api.AuthUserStatus{}
	}
	return api.AuthUserStatus{Exists: true, Active: u.Active && u.PasswordHash != "", Role: u.Role, DisplayName: u.DisplayName, Tag: PasswordTag(u.PasswordHash)}
}

// applyUserPatch writes the edited fields.
func applyUserPatch(u *User, p api.UserPatch, at string) {
	if p.DisplayName != nil {
		u.DisplayName = *p.DisplayName
	}
	if p.Email != nil {
		u.Email = *p.Email
	}
	if p.Role != nil {
		u.Role = *p.Role
	}
	if p.Active != nil {
		u.Active = *p.Active
	}
	if p.AgentID != nil {
		u.AgentID = *p.AgentID
	}
	u.UpdatedAt = at
}
