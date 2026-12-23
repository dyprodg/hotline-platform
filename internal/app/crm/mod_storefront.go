package crm

// v5: the public storefront of the fictional HelvetiaTel AG (/helvetiatel)
// and the customer self-service realm (/portal/login). HelvetiaTel AG does
// not exist: an order is a simulation, but it creates real records in this
// demo CRM (customer, contracts, the first QR invoice, an inbox ticket and
// live events), so it shows up in /crm, /inbox and /flow at once.
//
// Trust model of the routes:
//
//	/v1/shop/*             public. Reached through wallboard-api's shop
//	                       proxy, which sets X-Hotline-Client (the client
//	                       address) after dropping every inbound
//	                       X-Hotline-* header. The staff proxy refuses them.
//	/v1/customer-portal/*  only with X-Hotline-Customer, which wallboard-api
//	                       sets from a verified customer session. The
//	                       customer id never comes from a path, a query or
//	                       a body; a request that also names a staff user
//	                       (X-Hotline-User) is not a customer request.
//	/v1/internal/customer-auth/verify  wallboard-api's login check.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dyprodg/hotline-platform/internal/omni"
	opsapi "github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

const (
	// customerHeader names the signed-in customer; only wallboard-api's
	// customer proxy sets it.
	customerHeader = "X-Hotline-Customer"
	// clientHeader is the client address wallboard-api's shop proxy saw.
	clientHeader = "X-Hotline-Client"

	// demoPassword opens the demo accounts C-1001 to C-1030. It is printed
	// on the login page: a public demo credential, not a secret.
	demoPassword = "demo-helvetiatel" //nolint:gosec // public demo credential, documented on the login page
	demoFirst    = 1001
	demoLast     = 1030

	shopOrdersPerHour   = 3
	shopOrdersPerDay    = 200
	shopContactsPerHour = 5
	shopContactsPerDay  = 500
	// maxShopCustomers bounds what the storefront may add before a demo
	// reset; crm-service runs in 256 MiB.
	maxShopCustomers = 2000
	maxShopProducts  = 8
	minShopPassword  = 12
	maxShopNameLen   = 40
	storefrontActor  = "storefront"
)

var (
	customerIDPattern = regexp.MustCompile(`^C-\d{4,6}$`)
	voiceSessionClean = regexp.MustCompile(`[^a-z0-9-]`)
	// commonPasswords are refused for new accounts even when long enough.
	commonPasswords = []string{
		"passwort1234", "password1234", "123456789012", "1234567890123", "qwertzuiop12",
		"helvetiatel12", "helvetiatel123", "hallohallo12", "000000000000", "aaaaaaaaaaaa",
	}
)

// --- limits ---------------------------------------------------------------

// quota allows limit hits per key within a fixed window.
type quota struct {
	mu    sync.Mutex
	limit int
	per   time.Duration
	hits  map[string]quotaWindow
}

type quotaWindow struct {
	start time.Time
	n     int
}

func newQuota(limit int, per time.Duration) *quota {
	return &quota{limit: limit, per: per, hits: map[string]quotaWindow{}}
}

// take records one hit, or reports false when the key has used up its window.
func (q *quota) take(key string, now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	w, ok := q.hits[key]
	if !ok || now.Sub(w.start) >= q.per || now.Before(w.start) {
		w = quotaWindow{start: now}
	}
	if w.n >= q.limit {
		return false
	}
	if !ok && len(q.hits) >= maxTrackedAddresses {
		for k, old := range q.hits {
			if now.Sub(old.start) >= q.per {
				delete(q.hits, k)
			}
		}
		if len(q.hits) >= maxTrackedAddresses {
			return false // under a flood of addresses, fail closed
		}
	}
	w.n++
	q.hits[key] = w
	return true
}

// dailyCap allows limit hits per calendar day in Zurich.
type dailyCap struct {
	mu    sync.Mutex
	limit int
	day   string
	n     int
}

func (d *dailyCap) take(now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	today := now.In(omni.Zurich).Format(time.DateOnly)
	if today != d.day {
		d.day, d.n = today, 0
	}
	if d.n >= d.limit {
		return false
	}
	d.n++
	return true
}

// storefront holds the customer credentials and the public write limits.
type storefront struct {
	mu        sync.Mutex
	creds     map[string]string // customer id -> Argon2id hash, for storefront accounts
	created   int               // storefront customers since the last reset
	orderIP   *quota
	contactIP *quota
	orderDay  *dailyCap
	contactDy *dailyCap
	demoHash  func() string
	decoyHash func() string
}

func newStorefront() *storefront {
	hashOnce := func(pw string) func() string {
		return sync.OnceValue(func() string {
			h, err := telco.HashPassword(pw)
			if err != nil {
				return ""
			}
			return h
		})
	}
	return &storefront{
		creds:     map[string]string{},
		orderIP:   newQuota(shopOrdersPerHour, time.Hour),
		contactIP: newQuota(shopContactsPerHour, time.Hour),
		orderDay:  &dailyCap{limit: shopOrdersPerDay},
		contactDy: &dailyCap{limit: shopContactsPerDay},
		demoHash:  hashOnce(demoPassword),
		decoyHash: hashOnce("decoy-customer-password-for-timing"),
	}
}

// reset forgets the storefront accounts; the demo reset removes their
// customers. The daily caps stay: a reset is no way around them.
func (f *storefront) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.creds)
	f.created = 0
}

// client is the address a shop request came from, as wallboard-api saw it.
func client(r *http.Request) string {
	if c := strings.TrimSpace(r.Header.Get(clientHeader)); c != "" && len(c) <= 64 {
		return c
	}
	return "direct"
}

// --- routes ---------------------------------------------------------------

func (s *Service) routesStorefront(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/shop/catalog", s.shopCatalog)
	mux.HandleFunc("POST /v1/shop/quote", s.shopQuote)
	mux.HandleFunc("GET /v1/shop/coverage", s.shopCoverage)
	mux.HandleFunc("GET /v1/shop/status", s.shopStatus)
	mux.HandleFunc("POST /v1/shop/triage", s.shopTriage)
	mux.HandleFunc("POST /v1/shop/orders", s.shopOrder)
	mux.HandleFunc("POST /v1/shop/contact", s.shopContact)

	mux.HandleFunc("POST /v1/internal/customer-auth/verify", s.customerVerify)

	mux.HandleFunc("GET /v1/customer-portal/overview", s.customerOverview)
	mux.HandleFunc("POST /v1/customer-portal/pay", s.customerPay)
	mux.HandleFunc("POST /v1/customer-portal/upgrade", s.customerUpgrade)
	mux.HandleFunc("POST /v1/customer-portal/cancel", s.customerCancel)
	mux.HandleFunc("POST /v1/customer-portal/tickets", s.customerTicket)
	mux.HandleFunc("POST /v1/customer-portal/voice-turn", s.customerVoiceTurn)
}

// publicPath reports the routes that take writes from anonymous visitors:
// their own limits apply.
func publicPath(path string) bool {
	return strings.HasPrefix(path, "/v1/shop/") || strings.HasPrefix(path, "/v1/customer-portal/")
}

// --- catalog and pricing --------------------------------------------------

type shopCatalogView struct {
	Products              []telco.Product `json:"products"`
	Bundles               []telco.Bundle  `json:"bundles"`
	FamilyDiscountPercent int             `json:"family_discount_percent"`
	VATRateBps            int             `json:"vat_rate_bps"`
	Version               string          `json:"catalog_version"`
}

func (s *Service) liveCatalog() (telco.Catalog, string) {
	v := s.eng.Catalog()
	h := fnv.New32a()
	for _, p := range v.Products {
		_, _ = fmt.Fprintf(h, "%s:%d:%d:%t;", p.Code, p.MonthlyRappen, p.OneOffRappen, p.Active)
	}
	for _, b := range v.Bundles {
		_, _ = fmt.Fprintf(h, "%s:%d;", b.Code, b.DiscountRappen)
	}
	return telco.Catalog{Products: v.Products, Bundles: v.Bundles, FamilyDiscountPercent: v.FamilyDiscountPercent},
		fmt.Sprintf("c-%08x", h.Sum32())
}

func (s *Service) shopCatalog(w http.ResponseWriter, _ *http.Request) {
	cat, version := s.liveCatalog()
	out := shopCatalogView{Products: []telco.Product{}, Bundles: cat.Bundles, FamilyDiscountPercent: cat.FamilyDiscountPercent,
		VATRateBps: api.VATRateBps, Version: version}
	for _, p := range cat.Products {
		if p.Active && p.Kind != telco.KindHardware {
			out.Products = append(out.Products, p)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type shopQuoteRequest struct {
	Products   []string `json:"products"`
	PostalCode string   `json:"postal_code,omitempty"`
}

type bundleHint struct {
	Bundle             string `json:"bundle"`
	BundleName         string `json:"bundle_name"`
	AddProduct         string `json:"add_product"`
	AddProductName     string `json:"add_product_name"`
	AddMonthlyRappen   int64  `json:"add_monthly_rappen"`
	ExtraSavingsRappen int64  `json:"extra_savings_rappen"`
}

// shopQuoteResult is the price of a basket. Catalog prices include 8.1 %
// Swiss VAT: the VAT fields are the share inside the totals, not a
// surcharge, and MonthlyRappen is what the customer pays.
type shopQuoteResult struct {
	Lines            []api.QuoteLine `json:"lines"`
	Bundle           string          `json:"bundle"`
	BundleName       string          `json:"bundle_name,omitempty"`
	ListRappen       int64           `json:"list_rappen"`
	MonthlyRappen    int64           `json:"monthly_rappen"`
	MonthlyVATRappen int64           `json:"monthly_vat_rappen"`
	OneOffRappen     int64           `json:"one_off_rappen"`
	OneOffVATRappen  int64           `json:"one_off_vat_rappen"`
	SavingsRappen    int64           `json:"savings_rappen"`
	VATRateBps       int             `json:"vat_rate_bps"`
	VATIncluded      bool            `json:"vat_included"`
	NextBundleHint   *bundleHint     `json:"next_bundle_hint,omitempty"`
	Coverage         *api.Coverage   `json:"coverage,omitempty"`
	Unavailable      []string        `json:"unavailable,omitempty"`
	CatalogVersion   string          `json:"catalog_version"`
}

// validBasket checks a basket against the live catalog: subscriptions and
// options only, one internet, TV and landline at most, options need their
// subscription. It answers the codes in order, or a sentence for the user.
func validBasket(cat telco.Catalog, codes []string) ([]string, string) {
	if len(codes) == 0 || len(codes) > maxShopProducts {
		return nil, "choose 1 to 8 products"
	}
	kinds := map[telco.ProductKind]int{}
	var out []string
	var addOns []telco.Product
	for _, code := range codes {
		p, ok := cat.Product(strings.TrimSpace(code))
		switch {
		case !ok:
			return nil, "unknown product code"
		case !p.Active:
			return nil, "this product is no longer sold"
		case p.Kind == telco.KindHardware:
			return nil, "hardware comes with its subscription"
		case p.Kind != telco.KindMobile && slices.Contains(out, p.Code):
			return nil, "only mobile plans can be ordered more than once"
		}
		out = append(out, p.Code)
		if p.Kind == telco.KindAddOn {
			addOns = append(addOns, p)
			continue
		}
		kinds[p.Kind]++
		if p.Kind != telco.KindMobile && kinds[p.Kind] > 1 {
			return nil, "one internet, one TV and one landline subscription at most"
		}
	}
	for _, p := range addOns {
		if kinds[p.ContractKind] == 0 {
			return nil, "the option " + p.Name + " needs a " + string(p.ContractKind) + " subscription"
		}
	}
	return out, ""
}

// deliverable reports whether an internet product reaches a postcode; the
// same rule as onboarding (telco.CheckCoverage).
func deliverable(cov api.Coverage, code string) bool {
	switch code {
	case telco.ProductFiber10G:
		return cov.Fiber10G
	case telco.ProductFiber1G:
		return cov.Fiber1G
	case telco.Product5GHome:
		return cov.Home5G
	}
	return true
}

// priceBasket prices a valid basket with the CRM's own engine.
func priceBasket(cat telco.Catalog, version string, codes []string, cov *api.Coverage) (shopQuoteResult, error) {
	p, err := cat.Price(codes)
	if err != nil {
		return shopQuoteResult{}, err
	}
	res := shopQuoteResult{
		Lines: p.Lines, Bundle: telco.BundleNone, ListRappen: p.MonthlyRappen + p.DiscountRappen,
		MonthlyRappen: p.MonthlyRappen, MonthlyVATRappen: telco.IncludedVAT(p.MonthlyRappen, api.VATRateBps),
		OneOffRappen: p.OneOffRappen, OneOffVATRappen: telco.IncludedVAT(p.OneOffRappen, api.VATRateBps),
		SavingsRappen: p.DiscountRappen, VATRateBps: api.VATRateBps, VATIncluded: true,
		Coverage: cov, CatalogVersion: version,
	}
	var current int64
	if p.Bundle != nil {
		res.Bundle, res.BundleName, current = p.Bundle.Code, p.Bundle.Name, p.Bundle.DiscountRappen
	}
	if cov != nil {
		for _, code := range codes {
			if pr, ok := cat.Product(code); ok && pr.Kind == telco.KindInternet && !deliverable(*cov, code) {
				res.Unavailable = append(res.Unavailable, pr.Name)
			}
		}
	}
	// The honest upsell: one more subscription that unlocks a bigger Kombi
	// discount, with what it costs and what it saves on top.
	have := map[telco.ProductKind]bool{}
	for _, code := range codes {
		if pr, ok := cat.Product(code); ok {
			have[pr.Kind] = true
		}
	}
	for _, kind := range []telco.ProductKind{telco.KindMobile, telco.KindInternet, telco.KindTV, telco.KindLandline} {
		if have[kind] {
			continue
		}
		entry, ok := entryLevel(cat, kind, cov)
		if !ok {
			continue
		}
		more, err := cat.Price(append(slices.Clone(codes), entry.Code))
		if err != nil || more.Bundle == nil || more.Bundle.DiscountRappen <= current {
			continue
		}
		h := &bundleHint{Bundle: more.Bundle.Code, BundleName: more.Bundle.Name, AddProduct: entry.Code, AddProductName: entry.Name,
			AddMonthlyRappen: more.MonthlyRappen - p.MonthlyRappen, ExtraSavingsRappen: more.Bundle.DiscountRappen - current}
		if res.NextBundleHint == nil || h.AddMonthlyRappen < res.NextBundleHint.AddMonthlyRappen {
			res.NextBundleHint = h
		}
	}
	return res, nil
}

// entryLevel is the cheapest active product of a kind that reaches the
// postcode.
func entryLevel(cat telco.Catalog, kind telco.ProductKind, cov *api.Coverage) (telco.Product, bool) {
	var best telco.Product
	found := false
	for _, p := range cat.Products {
		if p.Kind != kind || !p.Active || (cov != nil && kind == telco.KindInternet && !deliverable(*cov, p.Code)) {
			continue
		}
		if !found || p.MonthlyRappen < best.MonthlyRappen {
			best, found = p, true
		}
	}
	return best, found
}

func (s *Service) shopQuote(w http.ResponseWriter, r *http.Request) {
	var req shopQuoteRequest
	if !decode(w, r, &req) {
		return
	}
	cat, version := s.liveCatalog()
	codes, msg := validBasket(cat, req.Products)
	if msg != "" {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, msg)
		return
	}
	var cov *api.Coverage
	if strings.TrimSpace(req.PostalCode) != "" {
		c, err := telco.CheckCoverage(req.PostalCode)
		if err != nil {
			s.fail(w, err)
			return
		}
		cov = &c
	}
	res, err := priceBasket(cat, version, codes, cov)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type shopCoverageView struct {
	api.Coverage
	Region   string   `json:"region"`
	Products []string `json:"products"`
}

func (s *Service) shopCoverage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	plz := q.Get("plz")
	if plz == "" {
		plz = q.Get("postal_code")
	}
	cov, err := telco.CheckCoverage(plz)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := shopCoverageView{Coverage: cov, Region: regionForPostal(cov.PostalCode), Products: []string{}}
	cat, _ := s.liveCatalog()
	for _, p := range cat.Products {
		if p.Active && p.Kind == telco.KindInternet && deliverable(cov, p.Code) {
			out.Products = append(out.Products, p.Code)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- network status -------------------------------------------------------

// Service states, best first.
const (
	stateOperational = "operational"
	stateDegraded    = "degraded"
	stateOutage      = "outage"
)

var stateRank = map[string]int{stateOperational: 0, stateDegraded: 1, stateOutage: 2}

// shopRegions are the four service regions of the fictional operator and
// the contact-center site that serves each.
var shopRegions = []struct{ code, name, site string }{
	{"ZH", "Zürich", "site_zh"}, {"BE", "Bern", "site_be"}, {"GE", "Genève", "site_ge"}, {"TI", "Ticino", "site_ti"},
}

var shopServices = []string{"mobile", "internet", "tv", "landline", "support"}

type effect struct{ region, service, state string }

// incidentEffects is what a WFM incident preset means for the public
// status page.
var incidentEffects = map[string]struct {
	title   string
	effects []effect
}{
	wfm.IncidentFiberOutageLugano: {"Glasfaser-Unterbruch im Sottoceneri (Lugano)", []effect{
		{"TI", "internet", stateOutage}, {"TI", "tv", stateOutage}, {"TI", "support", stateDegraded}}},
	wfm.IncidentVIPOutage: {"Störung Geschäftskunden-Telefonie (MPLS/SIP)", []effect{
		{"ZH", "landline", stateDegraded}, {"BE", "landline", stateDegraded}}},
	wfm.IncidentDoubleBilling: {"Doppelte Belastung bei der Monatsrechnung, längere Wartezeiten", []effect{
		{"ZH", "support", stateDegraded}, {"BE", "support", stateDegraded}, {"GE", "support", stateDegraded}, {"TI", "support", stateDegraded}}},
	wfm.IncidentBlackFriday: {"Hohe Nachfrage durch die Kombi-Aktion, längere Wartezeiten", []effect{
		{"ZH", "support", stateDegraded}, {"BE", "support", stateDegraded}}},
	wfm.IncidentFluWave: {"Personalengpass im Kundendienst, längere Wartezeiten", []effect{
		{"ZH", "support", stateDegraded}, {"BE", "support", stateDegraded}, {"GE", "support", stateDegraded}, {"TI", "support", stateDegraded}}},
}

type regionService struct {
	Kind  string `json:"kind"`
	State string `json:"state"`
}

type regionStatus struct {
	Code     string          `json:"code"`
	Name     string          `json:"name"`
	State    string          `json:"state"`
	SiteUp   bool            `json:"site_up"`
	Services []regionService `json:"services"`
}

type shopIncident struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	State    string   `json:"state"`
	Regions  []string `json:"regions"`
	Services []string `json:"services"`
}

// shopStatusView is the public network status. It carries counts and
// states only: no customer, agent or caller data.
type shopStatusView struct {
	UpdatedAt    string         `json:"updated_at"`
	State        string         `json:"state"`
	CallsWaiting int            `json:"calls_waiting"`
	Regions      []regionStatus `json:"regions"`
	Incidents    []shopIncident `json:"incidents"`
}

// regionForPostal maps a Swiss postcode to a service region.
func regionForPostal(plz string) string {
	switch {
	case len(plz) != 4:
		return "ZH"
	case plz[0] == '6' && plz[1] >= '5':
		return "TI"
	case plz[0] == '1':
		return "GE"
	case plz[0] == '2' || plz[0] == '3' || plz[0] == '4':
		return "BE"
	}
	return "ZH"
}

func worse(a, b string) string {
	if stateRank[b] > stateRank[a] {
		return b
	}
	return a
}

// networkStatus derives the public status from the live operation: WFM
// incident presets and contact-center sites of the ACD.
func (s *Service) networkStatus() shopStatusView {
	states := map[string]map[string]string{}
	for _, rg := range shopRegions {
		states[rg.code] = map[string]string{}
		for _, sv := range shopServices {
			states[rg.code][sv] = stateOperational
		}
	}
	out := shopStatusView{UpdatedAt: s.now().In(omni.Zurich).Format(time.RFC3339), State: stateOperational,
		Regions: []regionStatus{}, Incidents: []shopIncident{}}
	model := s.wfm.Model()
	for _, id := range model.ActiveIncidents() {
		fx, ok := incidentEffects[id]
		if !ok {
			continue
		}
		in := shopIncident{ID: id, Title: fx.title, State: stateOperational}
		for _, e := range fx.effects {
			states[e.region][e.service] = worse(states[e.region][e.service], e.state)
			in.State = worse(in.State, e.state)
			if !slices.Contains(in.Regions, e.region) {
				in.Regions = append(in.Regions, e.region)
			}
			if !slices.Contains(in.Services, e.service) {
				in.Services = append(in.Services, e.service)
			}
		}
		out.Incidents = append(out.Incidents, in)
	}
	up := map[string]bool{}
	for _, site := range s.v4.acd.eng.Sites() {
		up[site.ID] = site.Up
	}
	for _, rg := range shopRegions {
		siteUp, known := up[rg.site]
		if known && !siteUp {
			states[rg.code]["support"] = worse(states[rg.code]["support"], stateDegraded)
			out.Incidents = append(out.Incidents, shopIncident{ID: "site_down_" + strings.ToLower(rg.code),
				Title: "Kundendienst-Standort " + rg.name + " nicht erreichbar, Anrufe werden umgeleitet",
				State: stateDegraded, Regions: []string{rg.code}, Services: []string{"support"}})
		}
		reg := regionStatus{Code: rg.code, Name: rg.name, State: stateOperational, SiteUp: !known || siteUp}
		for _, sv := range shopServices {
			st := states[rg.code][sv]
			reg.Services = append(reg.Services, regionService{Kind: sv, State: st})
			reg.State = worse(reg.State, st)
		}
		out.State = worse(out.State, reg.State)
		out.Regions = append(out.Regions, reg)
	}
	for _, q := range s.v4.acd.eng.Snapshot().Queues {
		out.CallsWaiting += q.Waiting
	}
	return out
}

func (s *Service) shopStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.networkStatus())
}

// deflection tells a visitor about a known outage that explains the
// request, so they need not wait for an answer.
func (s *Service) deflection(intent, plz string) string {
	service := ""
	switch intent {
	case omni.IntentInternetOutage:
		service = "internet"
	case omni.IntentTVIssue:
		service = "tv"
	case omni.IntentLandlineIssue:
		service = "landline"
	default:
		return ""
	}
	region := ""
	if strings.TrimSpace(plz) != "" {
		region = regionForPostal(strings.TrimSpace(plz))
	}
	for _, in := range s.networkStatus().Incidents {
		if slices.Contains(in.Services, service) && (region == "" || slices.Contains(in.Regions, region)) {
			return "Bekannte Störung: " + in.Title + ". Unsere Technik arbeitet bereits daran, Sie müssen uns nicht anrufen."
		}
	}
	return ""
}

// --- triage preview and contact form --------------------------------------

type shopTriageRequest struct {
	Subject    string `json:"subject"`
	Body       string `json:"body"`
	Language   string `json:"language,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
}

type shopTriageView struct {
	Category   omni.Category  `json:"category"`
	Intent     string         `json:"intent"`
	Language   string         `json:"language"`
	Sentiment  omni.Sentiment `json:"sentiment"`
	Confidence int            `json:"confidence"`
	Summary    string         `json:"summary"`
	Deflection string         `json:"deflection,omitempty"`
}

func (s *Service) triageView(subject, body, lang, plz string) shopTriageView {
	t := omni.AnalyzeTicket(omni.TriageInput{Subject: subject, Body: body, Segment: omni.SegmentPrivate,
		Channel: omni.ChannelWebForm, LanguageHint: lang})
	return shopTriageView{Category: t.Category, Intent: t.DetectedIntent, Language: t.DetectedLanguage, Sentiment: t.Sentiment,
		Confidence: t.Confidence, Summary: t.Summary, Deflection: s.deflection(t.DetectedIntent, plz)}
}

// shopTriage previews the deterministic AI triage of a message. It stores
// nothing.
func (s *Service) shopTriage(w http.ResponseWriter, r *http.Request) {
	var req shopTriageRequest
	if !decode(w, r, &req) {
		return
	}
	if utf8.RuneCountInString(req.Subject)+utf8.RuneCountInString(req.Body) > 2200 {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "message too long")
		return
	}
	writeJSON(w, http.StatusOK, s.triageView(req.Subject, req.Body, req.Language, req.PostalCode))
}

type shopContactRequest struct {
	Subject    string `json:"subject"`
	Body       string `json:"body"`
	Language   string `json:"language,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	// CustomerRef is what the visitor typed as customer number. It is not
	// verified, so it is quoted in the message and never links the ticket.
	CustomerRef string `json:"customer_ref,omitempty"`
	// Website is a honeypot: people leave it empty, form robots fill it.
	Website string `json:"website,omitempty"`
}

type shopContactResult struct {
	TicketID string         `json:"ticket_id"`
	Status   string         `json:"status"`
	Triage   shopTriageView `json:"triage"`
}

func (s *Service) shopContact(w http.ResponseWriter, r *http.Request) {
	var req shopContactRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Website) != "" {
		// A robot: answer like a success, store nothing.
		writeJSON(w, http.StatusAccepted, shopContactResult{Status: "received"})
		return
	}
	lang := strings.TrimSpace(req.Language)
	if lang != "" && !slices.Contains([]string{"de", "fr", "it", "en"}, lang) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "language must be de, fr, it or en")
		return
	}
	now := s.now()
	if !s.shop.contactIP.take(client(r), now) {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "too many messages from this address; try again in an hour")
		return
	}
	if !s.shop.contactDy.take(now) {
		writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "the demo's message quota for today is used up; it resets at midnight")
		return
	}
	body := strings.TrimSpace(req.Body)
	if ref := strings.ToUpper(strings.TrimSpace(req.CustomerRef)); customerIDPattern.MatchString(ref) {
		body += "\n\n(Angegebene Kundennummer, nicht verifiziert: " + ref + ")"
	}
	t, err := s.inbox.Create(omni.CreateTicketRequest{CustomerName: "Website-Besucher", Segment: omni.SegmentPrivate,
		Channel: omni.ChannelWebForm, Language: lang, Subject: req.Subject, Body: body})
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.publishTicketEvent(eventTicketCreated, storefrontActor, t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusCreated, shopContactResult{TicketID: t.ID, Status: string(t.Status),
		Triage: s.triageView(req.Subject, req.Body, lang, req.PostalCode)})
}

// --- checkout -------------------------------------------------------------

type shopOrderRequest struct {
	Products       []string `json:"products"`
	Name           string   `json:"name"`
	BirthYear      int      `json:"birth_year"`
	Street         string   `json:"street"`
	PostalCode     string   `json:"postal_code"`
	City           string   `json:"city,omitempty"`
	Language       string   `json:"language,omitempty"`
	Password       string   `json:"password"`
	AcceptFiction  bool     `json:"accept_fiction"`
	CatalogVersion string   `json:"catalog_version,omitempty"`
}

type shopOrderResult struct {
	OrderID          string `json:"order_id"`
	CustomerID       string `json:"customer_id"`
	Login            string `json:"login"`
	Email            string `json:"email"`
	Status           string `json:"status"`
	Bundle           string `json:"bundle"`
	MonthlyRappen    int64  `json:"monthly_rappen"`
	MonthlyVATRappen int64  `json:"monthly_vat_rappen"`
	InvoiceID        string `json:"invoice_id"`
	TicketID         string `json:"ticket_id"`
	PriceChanged     bool   `json:"price_changed"`
}

// shopName accepts letters, spaces and hyphens only, so no e-mail address,
// phone number or URL ends up as a customer name.
func shopName(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	n := utf8.RuneCountInString(s)
	if n < 2 || n > maxShopNameLen {
		return "", false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && r != ' ' && r != '-' {
			return "", false
		}
	}
	return s, true
}

func shopPassword(pw string) string {
	switch {
	case utf8.RuneCountInString(pw) < minShopPassword || len(pw) > telco.MaxPasswordLength:
		return "the password needs 12 to 128 characters"
	case pw == demoPassword || slices.Contains(commonPasswords, strings.ToLower(pw)):
		return "this password is too common; choose another"
	case strings.Count(pw, pw[:1]) == len(pw):
		return "this password is too simple; choose another"
	}
	return ""
}

// shopOrder places a simulated order: a real customer with contracts and
// the first QR invoice, a customer login, an onboarding ticket in the inbox
// and live events. Nothing is paid and no contract exists outside the demo.
func (s *Service) shopOrder(w http.ResponseWriter, r *http.Request) {
	var req shopOrderRequest
	if !decode(w, r, &req) {
		return
	}
	bad := func(msg string) { writeError(w, http.StatusBadRequest, api.ErrBadRequest, msg) }
	if !req.AcceptFiction {
		bad("confirm that this is a fictional demo and no contract comes into being")
		return
	}
	name, ok := shopName(req.Name)
	if !ok {
		bad("name: 2 to 40 letters, spaces or hyphens; please no real names")
		return
	}
	now := s.now()
	if req.BirthYear < 1930 || req.BirthYear > now.Year()-18 {
		bad("birth_year must be between 1930 and " + strconv.Itoa(now.Year()-18))
		return
	}
	if msg := shopPassword(req.Password); msg != "" {
		bad(msg)
		return
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "de"
	}
	cat, version := s.liveCatalog()
	codes, msg := validBasket(cat, req.Products)
	if msg != "" {
		bad(msg)
		return
	}
	cov, err := telco.CheckCoverage(req.PostalCode)
	if err != nil {
		s.fail(w, err)
		return
	}
	quote, err := priceBasket(cat, version, codes, &cov)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(quote.Unavailable) > 0 {
		writeError(w, http.StatusConflict, api.ErrConflict, quote.Unavailable[0]+" is not available at this postcode")
		return
	}
	s.shop.mu.Lock()
	full := s.shop.created >= maxShopCustomers
	s.shop.mu.Unlock()
	if full {
		writeError(w, http.StatusServiceUnavailable, api.ErrUnavailable, "the demo is full until tonight's reset")
		return
	}
	if !s.shop.orderIP.take(client(r), now) {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "too many orders from this address; try again in an hour")
		return
	}
	if !s.shop.orderDay.take(now) {
		writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "the demo's order quota for today is used up; it resets at midnight")
		return
	}
	release, ok := s.hashSlot(w, r)
	if !ok {
		return
	}
	hash, err := telco.HashPassword(req.Password)
	release()
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
		return
	}
	caller := telco.Caller{Agent: telco.AgentL1, Via: telco.ViaREST, User: storefrontActor}
	ov, err := s.eng.CreateCustomer(caller, api.CustomerCreateRequest{
		Name: name, Segment: "private", Language: lang, Street: req.Street, PostalCode: cov.PostalCode, City: req.City,
		BirthDate: fmt.Sprintf("%04d-06-15", req.BirthYear), Products: codes,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	id := ov.Customer.ID
	s.shop.mu.Lock()
	s.shop.creds[id] = hash
	s.shop.created++
	s.shop.mu.Unlock()

	orderID := "O-" + strings.TrimPrefix(id, "C-")
	res := shopOrderResult{OrderID: orderID, CustomerID: id, Login: id, Email: ov.Customer.Email, Status: "received",
		Bundle: quote.Bundle, MonthlyRappen: quote.MonthlyRappen, MonthlyVATRappen: quote.MonthlyVATRappen,
		PriceChanged: req.CatalogVersion != "" && req.CatalogVersion != version}
	if len(ov.Invoices) > 0 {
		res.InvoiceID = ov.Invoices[0].ID
	}
	names := make([]string, 0, len(codes))
	for _, code := range codes {
		if p, ok := cat.Product(code); ok {
			names = append(names, p.Name)
		}
	}
	t, err := s.inbox.Create(omni.CreateTicketRequest{CustomerID: id, CustomerName: name, Segment: omni.SegmentPrivate,
		Channel: omni.ChannelWebForm, Language: lang,
		Subject: "Neue Bestellung " + orderID + " über die Website (Simulation)",
		Body: "Bestellung " + orderID + " über helvetiatel (Simulation): " + strings.Join(names, ", ") +
			". Monatlich " + telco.CHF(quote.MonthlyRappen) + " inkl. MWST. Bitte Willkommensanruf planen."})
	if err == nil {
		res.TicketID = t.ID
		s.publishTicketEvent(eventTicketCreated, storefrontActor, t, api.EdgeAgentCRM)
	} else {
		s.log.Warn("storefront order without inbox ticket", "order", orderID, "err", err)
	}
	s.v4.bus.Publish(opsapi.OpsEvent{Kind: opsapi.EventIntegrationActionExecuted, ID: orderID, CustomerID: id,
		Why:  "storefront order " + orderID + " (simulation)",
		Data: map[string]any{"system": storefrontActor, "action": "order.placed", "bundle": quote.Bundle, "monthly_rappen": quote.MonthlyRappen}})
	s.log.Info("storefront order", "order", orderID, "customer", id, "bundle", quote.Bundle)
	writeJSON(w, http.StatusCreated, res)
}

// --- customer login -------------------------------------------------------

type customerVerifyRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type customerVerifyResult struct {
	OK          bool   `json:"ok"`
	CustomerID  string `json:"customer_id,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Tag         string `json:"tag,omitempty"`
	Demo        bool   `json:"demo,omitempty"`
}

// demoAccount reports whether a customer number is one of the public demo
// accounts.
func demoAccount(id string) bool {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "C-"))
	return err == nil && n >= demoFirst && n <= demoLast
}

// resolveLogin finds the customer a login names: a customer number or the
// customer's (synthetic) e-mail address.
func (s *Service) resolveLogin(login string) (api.Customer, bool) {
	login = strings.TrimSpace(login)
	if len(login) == 0 || len(login) > 120 {
		return api.Customer{}, false
	}
	if id := strings.ToUpper(login); customerIDPattern.MatchString(id) {
		return s.lookupCRMCustomer(id)
	}
	if !strings.Contains(login, "@") {
		return api.Customer{}, false
	}
	for _, c := range s.eng.Customers(login, api.MaxPageLimit) {
		if strings.EqualFold(c.Email, login) {
			return c, true
		}
	}
	return api.Customer{}, false
}

// customerVerify checks a customer login for wallboard-api. Exactly one
// Argon2id hash runs whether or not the account exists, under the same two
// slots as the staff logins, so neither time nor memory tells anything.
func (s *Service) customerVerify(w http.ResponseWriter, r *http.Request) {
	if !direct(w, r) {
		return
	}
	var req customerVerifyRequest
	if !decode(w, r, &req) {
		return
	}
	cust, known := s.resolveLogin(req.Login)
	release, ok := s.hashSlot(w, r)
	if !ok {
		return
	}
	defer release()
	hash, demo := "", false
	if known {
		s.shop.mu.Lock()
		hash = s.shop.creds[cust.ID]
		s.shop.mu.Unlock()
		if hash == "" && demoAccount(cust.ID) {
			hash, demo = s.shop.demoHash(), true
		}
	}
	usable := hash != ""
	if !usable {
		hash = s.shop.decoyHash()
	}
	pw := req.Password
	if len(pw) > telco.MaxPasswordLength {
		pw, usable = pw[:telco.MaxPasswordLength], false
	}
	if !telco.VerifyPassword(hash, pw) || !usable {
		writeJSON(w, http.StatusOK, customerVerifyResult{})
		return
	}
	writeJSON(w, http.StatusOK, customerVerifyResult{OK: true, CustomerID: cust.ID, DisplayName: cust.Name,
		Tag: telco.PasswordTag(hash), Demo: demo})
}

// --- customer self-service ------------------------------------------------

// selfService resolves the signed-in customer. Without wallboard-api's
// customer header, or with a staff user beside it, the route does not
// exist.
func (s *Service) selfService(w http.ResponseWriter, r *http.Request) (api.Customer, telco.Caller, bool) {
	id := r.Header.Get(customerHeader)
	if r.Header.Get(userHeader) != "" || !customerIDPattern.MatchString(id) {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
		return api.Customer{}, telco.Caller{}, false
	}
	cust, ok := s.lookupCRMCustomer(id)
	if !ok {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "customer not found")
		return api.Customer{}, telco.Caller{}, false
	}
	return cust, telco.Caller{Agent: telco.AgentL1, Via: telco.ViaREST, User: "customer:" + cust.ID}, true
}

type customerOverviewView struct {
	Overview        api.CustomerOverview   `json:"overview"`
	Invoices        []api.Invoice          `json:"invoices"`
	Tickets         []omni.Ticket          `json:"tickets"`
	RetentionOffers []telco.RetentionOffer `json:"retention_offers"`
	Region          regionStatus           `json:"region"`
	Demo            bool                   `json:"demo"`
}

func (s *Service) customerOverview(w http.ResponseWriter, r *http.Request) {
	cust, c, ok := s.selfService(w, r)
	if !ok {
		return
	}
	ov, err := s.eng.Overview(c, cust.ID, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	invoices, err := s.eng.Invoices(c, cust.ID, "", 12)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := customerOverviewView{Overview: ov, Invoices: invoices, Tickets: s.inbox.List(omni.TicketFilter{CustomerID: cust.ID}),
		RetentionOffers: []telco.RetentionOffer{}, Demo: demoAccount(cust.ID)}
	for _, o := range s.eng.Catalog().RetentionOffers {
		if o.Active {
			out.RetentionOffers = append(out.RetentionOffers, o)
		}
	}
	code := regionForPostal(ov.Customer.PostalCode)
	for _, rg := range s.networkStatus().Regions {
		if rg.Code == code {
			out.Region = rg
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type customerPayRequest struct {
	InvoiceID string `json:"invoice_id"`
	Outcome   string `json:"outcome"` // success | declined
}

type customerPayResult struct {
	Outcome string      `json:"outcome"`
	Invoice api.Invoice `json:"invoice"`
	Message string      `json:"message"`
}

// customerPay simulates a payment of one of the customer's own invoices.
// No money moves: "success" books a QR-bill payment in the demo CRM,
// "declined" changes nothing.
func (s *Service) customerPay(w http.ResponseWriter, r *http.Request) {
	cust, c, ok := s.selfService(w, r)
	if !ok {
		return
	}
	var req customerPayRequest
	if !decode(w, r, &req) {
		return
	}
	invoices, err := s.eng.Invoices(c, cust.ID, "", api.MaxPageLimit)
	if err != nil {
		s.fail(w, err)
		return
	}
	i := slices.IndexFunc(invoices, func(inv api.Invoice) bool { return inv.ID == strings.TrimSpace(req.InvoiceID) })
	if i < 0 {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "invoice not found")
		return
	}
	switch req.Outcome {
	case "declined":
		writeJSON(w, http.StatusOK, customerPayResult{Outcome: "declined", Invoice: invoices[i],
			Message: "Simulation: Die Zahlung wurde abgelehnt. Es wurde nichts verbucht."})
	case "success", "":
		inv, err := s.eng.PayInvoice(c, cust.ID, invoices[i].ID, api.PaymentRequest{Method: api.PaymentQRBill, Reference: "SIMULATION"})
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, customerPayResult{Outcome: "paid", Invoice: inv,
			Message: "Simulation: Die Rechnung ist als bezahlt verbucht. Es ist kein Geld geflossen."})
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "outcome must be success or declined")
	}
}

type customerUpgradeRequest struct {
	Target  string `json:"target"`
	Confirm bool   `json:"confirm"`
}

type customerUpgradeResult struct {
	Outcome        string `json:"outcome"` // preview | confirmed | escalated
	Target         string `json:"target"`
	TargetName     string `json:"target_name"`
	BeforeRappen   int64  `json:"before_rappen"`
	AfterRappen    int64  `json:"after_rappen"`
	BundleAfter    string `json:"bundle_after"`
	Message        string `json:"message"`
	ReceiptID      string `json:"receipt_id,omitempty"`
	CaseID         string `json:"case_id,omitempty"`
	VATAfterRappen int64  `json:"vat_after_rappen"`
}

// customerUpgrade previews or books a product change with the CRM's own
// pricing and policy: a plan of a kind the customer has replaces it, an
// option or a new subscription is added.
func (s *Service) customerUpgrade(w http.ResponseWriter, r *http.Request) {
	cust, c, ok := s.selfService(w, r)
	if !ok {
		return
	}
	var req customerUpgradeRequest
	if !decode(w, r, &req) {
		return
	}
	ov, err := s.eng.Overview(c, cust.ID, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	cat, _ := s.liveCatalog()
	target, found := cat.Product(strings.TrimSpace(req.Target))
	if !found || !target.Active || target.Kind == telco.KindHardware {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown or unavailable product")
		return
	}
	var current []string
	for _, k := range ov.Contracts {
		if k.Status == api.ContractStatusActive && k.Code != "" {
			current = append(current, k.Code)
		}
	}
	after := slices.Clone(current)
	kind := api.ChangeAddOption
	if target.Kind == telco.KindMobile || target.Kind == telco.KindInternet || target.Kind == telco.KindTV {
		for i, code := range after {
			if p, ok := cat.Product(code); ok && p.Kind == target.Kind {
				after[i], kind = target.Code, api.ChangePlan
				break
			}
		}
	}
	if kind == api.ChangeAddOption {
		after = append(after, target.Code)
	}
	if slices.Equal(after, current) || (kind == api.ChangeAddOption && target.Kind != telco.KindMobile && slices.Contains(current, target.Code)) {
		writeError(w, http.StatusConflict, api.ErrConflict, "you already have this product")
		return
	}
	before, err := cat.Price(current)
	if err != nil {
		s.fail(w, err)
		return
	}
	next, err := cat.Price(after)
	if err != nil {
		s.fail(w, err)
		return
	}
	res := customerUpgradeResult{Outcome: "preview", Target: target.Code, TargetName: target.Name,
		BeforeRappen: before.MonthlyRappen, AfterRappen: next.MonthlyRappen, BundleAfter: telco.BundleNone,
		VATAfterRappen: telco.IncludedVAT(next.MonthlyRappen, api.VATRateBps)}
	if next.Bundle != nil {
		res.BundleAfter = next.Bundle.Name
	}
	if !req.Confirm {
		writeJSON(w, http.StatusOK, res)
		return
	}
	d, err := s.eng.RequestChange(c, api.ChangeRequest{CustomerID: cust.ID, Kind: kind, Target: target.Code, Reason: "self-service upgrade"}, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	switch d.Outcome {
	case api.OutcomeDraft:
		rc, err := s.eng.Confirm(c, d.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		res.Outcome, res.ReceiptID, res.Message = "confirmed", rc.ID, rc.Summary
	case api.OutcomeEscalated:
		res.Outcome, res.CaseID, res.Message = "escalated", d.CaseID, "Ihr Wunsch liegt beim 2nd-Level-Team zur Prüfung."
	default:
		writeError(w, http.StatusForbidden, api.ErrForbidden, d.Summary)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type customerCancelRequest struct {
	ContractID string `json:"contract_id"`
	Reason     string `json:"reason"`               // price | move_abroad | competitor | quality | other
	Step       string `json:"step"`                 // offer | confirm | accept_offer
	OfferCode  string `json:"offer_code,omitempty"` // with accept_offer
}

type customerCancelResult struct {
	Step     string                `json:"step"`
	Contract api.Contract          `json:"contract"`
	Offer    *telco.RetentionOffer `json:"offer,omitempty"`
	Message  string                `json:"message"`
	TicketID string                `json:"ticket_id,omitempty"`
}

// retentionFor picks the one honest offer that fits a reason.
func retentionFor(reason string) string {
	switch reason {
	case "price", "competitor":
		return telco.Retention20For12
	case "quality":
		return telco.RetentionMeshPod
	case "move_abroad":
		return ""
	}
	return telco.RetentionLoyalty
}

// customerCancel is the self-service cancellation with one retention
// offer: "offer" shows it and changes nothing, "confirm" gives notice,
// "accept_offer" keeps the contract with the offer.
func (s *Service) customerCancel(w http.ResponseWriter, r *http.Request) {
	cust, c, ok := s.selfService(w, r)
	if !ok {
		return
	}
	var req customerCancelRequest
	if !decode(w, r, &req) {
		return
	}
	reasons := []string{"price", "move_abroad", "competitor", "quality", "other"}
	if !slices.Contains(reasons, req.Reason) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "reason must be price, move_abroad, competitor, quality or other")
		return
	}
	ov, err := s.eng.Overview(c, cust.ID, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	i := slices.IndexFunc(ov.Contracts, func(k api.Contract) bool { return k.ID == strings.ToUpper(strings.TrimSpace(req.ContractID)) })
	if i < 0 {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "contract not found")
		return
	}
	k := ov.Contracts[i]
	offerFor := func(code string) *telco.RetentionOffer {
		for _, o := range s.eng.Catalog().RetentionOffers {
			if o.Code == code && o.Active {
				return &o
			}
		}
		return nil
	}
	switch req.Step {
	case "offer":
		if k.Status != api.ContractStatusActive {
			writeError(w, http.StatusConflict, api.ErrConflict, "the contract is already under notice or terminated")
			return
		}
		res := customerCancelResult{Step: "offer", Contract: k, Offer: offerFor(retentionFor(req.Reason)),
			Message: "Bevor Sie kündigen: ein Angebot, das zu Ihrem Grund passt. Sie können es ablehnen."}
		if res.Offer == nil {
			res.Message = "Für diesen Grund haben wir kein passendes Angebot. Sie können direkt kündigen."
		}
		writeJSON(w, http.StatusOK, res)
	case "confirm":
		cr, err := s.eng.CancelContract(c, cust.ID, k.ID, api.CancellationRequest{Mode: api.CancelOrdinary, Reason: "self-service: " + req.Reason})
		if err != nil || cr.Outcome != api.OutcomeOK {
			s.contractAnswer(w, cr, err)
			return
		}
		res := customerCancelResult{Step: "confirmed", Contract: cr.Contract, Message: cr.Message}
		if t, err := s.inbox.Create(omni.CreateTicketRequest{CustomerID: cust.ID, CustomerName: cust.Name, Segment: cust.Segment,
			Channel: omni.ChannelWebForm, Language: cust.Language, Subject: "Kündigung " + k.ID + " über das Kundenportal",
			Body: "Ich kündige " + k.Product + " (" + k.ID + "). Grund: " + req.Reason + ". " + cr.Message}); err == nil {
			res.TicketID = t.ID
			s.publishTicketEvent(eventPortalSubmitted, "customer:"+cust.ID, t, api.EdgeAgentCRM)
		}
		writeJSON(w, http.StatusOK, res)
	case "accept_offer":
		offer := offerFor(strings.TrimSpace(req.OfferCode))
		if offer == nil {
			writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown or inactive retention offer")
			return
		}
		if k.Status == api.ContractStatusActive {
			cr, err := s.eng.CancelContract(c, cust.ID, k.ID, api.CancellationRequest{Mode: api.CancelOrdinary, Reason: "self-service: " + req.Reason})
			if err != nil || cr.Outcome != api.OutcomeOK {
				s.contractAnswer(w, cr, err)
				return
			}
		}
		rr, err := s.eng.RetainContract(c, cust.ID, k.ID, api.RetentionRequest{OfferCode: offer.Code, Reason: "self-service: " + req.Reason})
		if err != nil || rr.Outcome != api.OutcomeOK {
			s.contractAnswer(w, rr, err)
			return
		}
		writeJSON(w, http.StatusOK, customerCancelResult{Step: "retained", Contract: rr.Contract, Offer: offer, Message: rr.Message})
	default:
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "step must be offer, confirm or accept_offer")
	}
}

type customerTicketRequest struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (s *Service) customerTicket(w http.ResponseWriter, r *http.Request) {
	cust, _, ok := s.selfService(w, r)
	if !ok {
		return
	}
	var req customerTicketRequest
	if !decode(w, r, &req) {
		return
	}
	t, err := s.inbox.Create(omni.CreateTicketRequest{CustomerID: cust.ID, CustomerName: cust.Name, Segment: cust.Segment,
		Channel: omni.ChannelWebForm, Language: cust.Language, Subject: req.Subject, Body: req.Body})
	if err != nil {
		s.failOmni(w, err)
		return
	}
	s.publishTicketEvent(eventPortalSubmitted, "customer:"+cust.ID, t, api.EdgeAgentCRM)
	writeJSON(w, http.StatusCreated, t)
}

type customerVoiceRequest struct {
	Message string `json:"message"`
	Session string `json:"session,omitempty"`
}

// customerVoiceTurn is "Mit KI-Support sprechen": the zero-cost voice
// simulation, pre-scoped to the signed-in customer. The customer id is
// fixed, so naming another customer in the message changes nothing; the
// AI still asks for postcode and date of birth before it shows data.
func (s *Service) customerVoiceTurn(w http.ResponseWriter, r *http.Request) {
	cust, _, ok := s.selfService(w, r)
	if !ok {
		return
	}
	var req customerVoiceRequest
	if !decode(w, r, &req) {
		return
	}
	session := voiceSessionClean.ReplaceAllString(strings.ToLower(req.Session), "")
	if len(session) > 24 {
		session = session[:24]
	}
	b, err := json.Marshal(voiceTurnRequest{SessionID: "cust-" + strings.ToLower(cust.ID) + "-" + session, AgentLevel: defaultVoiceAgentL1,
		CustomerID: cust.ID, Message: req.Message})
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.ErrInternal, "internal error")
		return
	}
	inner := r.Clone(r.Context())
	inner.Body = io.NopCloser(bytes.NewReader(b))
	inner.ContentLength = int64(len(b))
	s.simulateVoiceTurn(w, inner)
}
