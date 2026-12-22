package crm

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// The routes of v3: accounts, the editable catalog, onboarding and master
// data, the contract lifecycle and billing. Reads are open like the rest of
// the API; writes are checked against the platform role wallboard-api
// passes in X-Hotline-Effective-Role.

// Who may use which group of write routes.
var (
	rolesAdmin = []api.PlatformRole{api.PlatformRoleAdmin}
	// rolesCatalog edit what is sold.
	rolesCatalog = []api.PlatformRole{api.PlatformRoleProductManager, api.PlatformRoleAdmin}
	// rolesDesk serve customers: onboarding, master data, notice, retention
	// and payments.
	rolesDesk = []api.PlatformRole{api.PlatformRoleAgentL1, api.PlatformRoleAgentL2, api.PlatformRoleSupervisor, api.PlatformRoleAdmin}
	// rolesBackOffice write invoices, run the dunning process and cancel on
	// behalf of the provider.
	rolesBackOffice = []api.PlatformRole{api.PlatformRoleAgentL2, api.PlatformRoleSupervisor, api.PlatformRoleAdmin}
	// rolesLifecycle may move the lifecycle date.
	rolesLifecycle = []api.PlatformRole{api.PlatformRoleSupervisor, api.PlatformRoleAdmin}
)

// bootstrapName is the shape of a name in wallboard-api's users file.
var bootstrapName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

func (s *Service) routesV3(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/users", s.listUsers)
	mux.HandleFunc("POST /v1/users", s.createUser)
	mux.HandleFunc("PATCH /v1/users/{username}", s.patchUser)
	mux.HandleFunc("POST /v1/users/{username}/password", s.resetPassword)
	mux.HandleFunc("DELETE /v1/users/{username}", s.deleteUser)
	mux.HandleFunc("POST /v1/internal/auth/verify", s.authVerify)
	mux.HandleFunc("GET /v1/internal/auth/user/{username}", s.authUser)

	mux.HandleFunc("POST /v1/catalog/products", s.createProduct)
	mux.HandleFunc("PATCH /v1/catalog/products/{code}", s.patchProduct)
	mux.HandleFunc("DELETE /v1/catalog/products/{code}", s.archiveProduct)
	mux.HandleFunc("PATCH /v1/catalog/bundles/{code}", s.patchBundle)
	mux.HandleFunc("POST /v1/catalog/retention-offers", s.saveRetentionOffer)
	mux.HandleFunc("DELETE /v1/catalog/retention-offers/{code}", s.deleteRetentionOffer)
	mux.HandleFunc("POST /v1/catalog/price-announcement", s.announcePrice)

	mux.HandleFunc("GET /v1/coverage", s.coverage)
	mux.HandleFunc("POST /v1/customers", s.createCustomer)
	mux.HandleFunc("PATCH /v1/customers/{id}", s.patchCustomer)
	mux.HandleFunc("GET /v1/customers/{id}/timeline", s.timeline)

	mux.HandleFunc("POST /v1/customers/{id}/contracts/{cid}/cancel", s.cancelContract)
	mux.HandleFunc("POST /v1/customers/{id}/contracts/{cid}/retain", s.retainContract)
	mux.HandleFunc("GET /v1/lifecycle/status", s.lifecycleStatus)
	mux.HandleFunc("POST /v1/lifecycle/advance", s.lifecycleAdvance)

	mux.HandleFunc("POST /v1/customers/{id}/invoices", s.createInvoice)
	mux.HandleFunc("POST /v1/customers/{id}/invoices/{inv}/items", s.addInvoiceItem)
	mux.HandleFunc("POST /v1/customers/{id}/invoices/{inv}/pay", s.payInvoice)
	mux.HandleFunc("POST /v1/customers/{id}/invoices/{inv}/dunning", s.dunInvoice)
}

// effectiveRole is the platform role a request acts in. Without the header
// the caller is trusted tooling on the internal port (tests, Call Lab, a
// stack without login) and acts as an administrator.
func effectiveRole(r *http.Request) (api.PlatformRole, bool) {
	v := r.Header.Get(effectiveRoleHeader)
	if v == "" {
		return api.PlatformRoleAdmin, true
	}
	return api.PlatformRole(v), api.ValidPlatformRole(v)
}

// allow refuses a request whose role is not among roles.
func allow(w http.ResponseWriter, r *http.Request, roles []api.PlatformRole) bool {
	role, ok := effectiveRole(r)
	if !ok || !slices.Contains(roles, role) {
		names := make([]string, len(roles))
		for i, n := range roles {
			names[i] = string(n)
		}
		writeError(w, http.StatusForbidden, api.ErrForbidden, "this needs the role "+strings.Join(names, " or "))
		return false
	}
	return true
}

// actor is caller after the role check.
func (s *Service) actor(w http.ResponseWriter, r *http.Request, roles []api.PlatformRole) (telco.Caller, bool) {
	if !allow(w, r, roles) {
		return telco.Caller{}, false
	}
	return s.caller(w, r)
}

// bootstrapUsers are the names wallboard-api reports from its users file.
func bootstrapUsers(r *http.Request) []string {
	var out []string
	for name := range strings.SplitSeq(r.Header.Get(bootstrapHeader), ",") {
		if name = strings.TrimSpace(name); bootstrapName.MatchString(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func isBootstrap(r *http.Request, name string) bool {
	return slices.ContainsFunc(bootstrapUsers(r), func(b string) bool { return strings.EqualFold(b, name) })
}

// logSafe strips line breaks before values reach structured logs.
func logSafe(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", "")
}

// hashSlot waits for one of the two Argon2id slots.
func (s *Service) hashSlot(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	select {
	case s.hashSlots <- struct{}{}:
		return func() { <-s.hashSlots }, true
	case <-r.Context().Done():
		writeError(w, http.StatusServiceUnavailable, api.ErrUnavailable, "request cancelled")
		return nil, false
	}
}

// --- accounts -------------------------------------------------------------

// listUsers lists every account: the bootstrap administrators of
// wallboard-api's users file first, then the accounts kept here. No answer
// carries a password hash. Names and e-mail addresses are not for anonymous
// visitors: on a stack without login the list needs public writes, as every
// change of the accounts does.
func (s *Service) listUsers(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, rolesAdmin) {
		return
	}
	if user(r) == anonymous && !s.cfg.PublicWrites {
		writeError(w, http.StatusForbidden, api.ErrReadOnly, "sign in to see the accounts")
		return
	}
	items := []api.UserAccount{}
	for _, name := range bootstrapUsers(r) {
		items = append(items, api.UserAccount{Username: name, DisplayName: name, Role: api.PlatformRoleAdmin, Active: true,
			Source: api.UserSourceBootstrap, HasPassword: true})
	}
	writeJSON(w, http.StatusOK, api.Page[api.UserAccount]{Items: append(items, s.eng.Users()...)})
}

func (s *Service) createUser(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesAdmin)
	if !ok {
		return
	}
	var req api.UserCreateRequest
	if !decode(w, r, &req) {
		return
	}
	release, ok := s.hashSlot(w, r)
	if !ok {
		return
	}
	u, err := s.eng.CreateUser(c, req, bootstrapUsers(r))
	release()
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("account created", "username", logSafe(u.Username), "role", logSafe(string(u.Role)), "by", logSafe(c.User))
	writeJSON(w, http.StatusCreated, u)
}

// managed refuses to change a bootstrap account: those live in
// wallboard-api's users file.
func managed(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("username")
	if isBootstrap(r, name) {
		writeError(w, http.StatusConflict, api.ErrConflict, "a bootstrap account is managed in the users file, not here")
		return "", false
	}
	return name, true
}

func (s *Service) patchUser(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesAdmin)
	if !ok {
		return
	}
	name, ok := managed(w, r)
	if !ok {
		return
	}
	var p api.UserPatch
	if !decode(w, r, &p) {
		return
	}
	u, err := s.eng.UpdateUser(c, name, p)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Service) resetPassword(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesAdmin)
	if !ok {
		return
	}
	name, ok := managed(w, r)
	if !ok {
		return
	}
	var req api.PasswordResetRequest
	if !decode(w, r, &req) {
		return
	}
	release, ok := s.hashSlot(w, r)
	if !ok {
		return
	}
	u, err := s.eng.ResetPassword(c, name, req.Password)
	release()
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("account password reset", "username", logSafe(u.Username), "by", logSafe(c.User))
	writeJSON(w, http.StatusOK, u)
}

func (s *Service) deleteUser(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesAdmin)
	if !ok {
		return
	}
	name, ok := managed(w, r)
	if !ok {
		return
	}
	u, err := s.eng.DeleteUser(c, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("account deleted", "username", logSafe(u.Username), "by", logSafe(c.User))
	writeJSON(w, http.StatusOK, u)
}

// direct refuses a request that came through wallboard-api's proxy, which
// always names a user: the internal routes are for wallboard-api itself.
func direct(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(userHeader) != "" {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
		return false
	}
	return true
}

// authVerify checks a login for wallboard-api. A wrong password, an unknown
// or inactive account and an account without a password all answer
// {"ok": false} after the same work.
func (s *Service) authVerify(w http.ResponseWriter, r *http.Request) {
	if !direct(w, r) {
		return
	}
	var req api.AuthVerifyRequest
	if !decode(w, r, &req) {
		return
	}
	release, ok := s.hashSlot(w, r)
	if !ok {
		return
	}
	res := s.eng.VerifyLogin(req.Username, req.Password)
	release()
	writeJSON(w, http.StatusOK, res)
}

// authUser tells wallboard-api whether a session of an account is still
// good.
func (s *Service) authUser(w http.ResponseWriter, r *http.Request) {
	if !direct(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.eng.UserStatus(r.PathValue("username")))
}

// --- catalog --------------------------------------------------------------

func (s *Service) createProduct(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	var in telco.ProductInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.eng.CreateProduct(c, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Service) patchProduct(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	var patch telco.ProductPatch
	if !decode(w, r, &patch) {
		return
	}
	p, err := s.eng.UpdateProduct(c, r.PathValue("code"), patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Service) archiveProduct(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	p, err := s.eng.ArchiveProduct(c, r.PathValue("code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Service) patchBundle(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	var patch telco.BundlePatch
	if !decode(w, r, &patch) {
		return
	}
	b, err := s.eng.UpdateBundle(c, r.PathValue("code"), patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Service) saveRetentionOffer(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	// A new offer is on sale unless the body says otherwise.
	o := telco.RetentionOffer{Active: true}
	if !decode(w, r, &o) {
		return
	}
	o, err := s.eng.SaveRetentionOffer(c, o)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Service) deleteRetentionOffer(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	o, err := s.eng.DeleteRetentionOffer(c, r.PathValue("code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Service) announcePrice(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesCatalog)
	if !ok {
		return
	}
	var req telco.PriceAnnouncementRequest
	if !decode(w, r, &req) {
		return
	}
	a, err := s.eng.AnnouncePrice(c, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// --- customers ------------------------------------------------------------

func (s *Service) coverage(w http.ResponseWriter, r *http.Request) {
	cov, err := telco.CheckCoverage(r.URL.Query().Get("postal_code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cov)
}

func (s *Service) createCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesDesk)
	if !ok {
		return
	}
	var req api.CustomerCreateRequest
	if !decode(w, r, &req) {
		return
	}
	ov, err := s.eng.CreateCustomer(c, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ov)
}

func (s *Service) patchCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesDesk)
	if !ok {
		return
	}
	var patch api.CustomerPatch
	if !decode(w, r, &patch) {
		return
	}
	res, err := s.eng.UpdateCustomer(c, r.PathValue("id"), patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// timeline lists a customer's history, oldest first; ?order=desc turns it
// around.
func (s *Service) timeline(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	order := q.Get("order")
	if order != "" && order != "asc" && order != "desc" {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "order must be asc or desc")
		return
	}
	events, err := s.eng.Timeline(c, r.PathValue("id"), q.Get("verification_id"), limit(r, api.MaxPageLimit, api.MaxAuditPageLimit), order == "desc")
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.Page[api.TimelineEvent]{Items: events})
}

// --- contract lifecycle ---------------------------------------------------

// contractAnswer writes the contract of a cancellation or retention, or the
// refusal the policy gave.
func (s *Service) contractAnswer(w http.ResponseWriter, res api.ContractResult, err error) {
	switch {
	case err != nil:
		s.fail(w, err)
	case res.Outcome == api.OutcomeVerificationRequired:
		writeError(w, http.StatusForbidden, api.ErrVerificationRequired, "verify the caller first")
	case res.Outcome != api.OutcomeOK:
		writeError(w, http.StatusForbidden, api.ErrForbidden, res.Message)
	default:
		writeJSON(w, http.StatusOK, res.Contract)
	}
}

func (s *Service) cancelContract(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesDesk)
	if !ok {
		return
	}
	var req api.CancellationRequest
	if !decode(w, r, &req) {
		return
	}
	if (req.Mode == api.CancelProviderDunning || req.Mode == api.CancelProviderFraud) && !allow(w, r, rolesBackOffice) {
		return
	}
	res, err := s.eng.CancelContract(c, r.PathValue("id"), r.PathValue("cid"), req)
	s.contractAnswer(w, res, err)
}

func (s *Service) retainContract(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesDesk)
	if !ok {
		return
	}
	var req api.RetentionRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.eng.RetainContract(c, r.PathValue("id"), r.PathValue("cid"), req)
	s.contractAnswer(w, res, err)
}

func (s *Service) lifecycleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.LifecycleStatus())
}

func (s *Service) lifecycleAdvance(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesLifecycle)
	if !ok {
		return
	}
	var req api.LifecycleAdvanceRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.eng.AdvanceLifecycle(c, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("lifecycle advanced", "date", res.LifecycleDate, "terminated", len(res.TerminatedContracts))
	writeJSON(w, http.StatusOK, res)
}

// --- billing --------------------------------------------------------------

// invoiceAnswer writes an invoice or the refusal.
func (s *Service) invoiceAnswer(w http.ResponseWriter, code int, inv api.Invoice, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, code, inv)
}

func (s *Service) createInvoice(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesBackOffice)
	if !ok {
		return
	}
	var req api.InvoiceCreateRequest
	if !decode(w, r, &req) {
		return
	}
	inv, err := s.eng.CreateInvoice(c, r.PathValue("id"), req)
	s.invoiceAnswer(w, http.StatusCreated, inv, err)
}

func (s *Service) addInvoiceItem(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesBackOffice)
	if !ok {
		return
	}
	var item api.InvoiceLineItem
	if !decode(w, r, &item) {
		return
	}
	inv, err := s.eng.AddInvoiceItem(c, r.PathValue("id"), r.PathValue("inv"), item)
	s.invoiceAnswer(w, http.StatusOK, inv, err)
}

func (s *Service) payInvoice(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesDesk)
	if !ok {
		return
	}
	var req api.PaymentRequest
	if !decode(w, r, &req) {
		return
	}
	inv, err := s.eng.PayInvoice(c, r.PathValue("id"), r.PathValue("inv"), req)
	s.invoiceAnswer(w, http.StatusOK, inv, err)
}

func (s *Service) dunInvoice(w http.ResponseWriter, r *http.Request) {
	c, ok := s.actor(w, r, rolesBackOffice)
	if !ok {
		return
	}
	var req api.DunningRequest
	if !decode(w, r, &req) {
		return
	}
	inv, err := s.eng.DunInvoice(c, r.PathValue("id"), r.PathValue("inv"), req)
	s.invoiceAnswer(w, http.StatusOK, inv, err)
}
