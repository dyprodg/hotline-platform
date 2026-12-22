package telco

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Editing the catalog. Product management changes what is sold: products,
// the Kombi bundles and the retention offers. A changed list price only
// applies to new contracts; an announced price change also reaches the
// running contracts and gives their customers a fee-free cancellation right.

// Bounds of catalog entries.
const (
	maxCatalogProducts  = 200
	maxRetentionOffers  = 50
	maxMonthlyRappen    = 100000 // CHF 1'000 a month
	maxOneOffRappen     = 500000 // CHF 5'000
	maxMinTermMonths    = 36
	maxNoticeDays       = 180
	announcementLeadDay = 30
)

var catalogCode = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)

var (
	coreKinds    = []ProductKind{KindMobile, KindInternet, KindTV, KindLandline}
	productKinds = []ProductKind{KindMobile, KindInternet, KindTV, KindLandline, KindAddOn, KindHardware}
)

// CatalogView is what GET /v1/catalog answers.
type CatalogView struct {
	Products              []Product           `json:"products"`
	Bundles               []Bundle            `json:"bundles"`
	FamilyDiscountPercent int                 `json:"family_discount_percent"`
	RetentionOffers       []RetentionOffer    `json:"retention_offers"`
	PriceAnnouncements    []PriceAnnouncement `json:"price_announcements"`
}

// ProductInput creates a product. MinTermMonths, NoticeDays and Active take
// their defaults when absent.
type ProductInput struct {
	Code          string      `json:"code"`
	Name          string      `json:"name"`
	Kind          ProductKind `json:"kind"`
	ContractKind  ProductKind `json:"contract_kind,omitempty"`
	MonthlyRappen int64       `json:"monthly_rappen"`
	OneOffRappen  int64       `json:"one_off_rappen,omitempty"`
	Includes      string      `json:"includes,omitempty"`
	Description   string      `json:"description"`
	MinTermMonths *int        `json:"min_term_months,omitempty"`
	NoticeDays    *int        `json:"notice_days,omitempty"`
	Active        *bool       `json:"active,omitempty"`
}

// ProductPatch edits a product. Absent fields stay; the code and the kind
// cannot change and are only accepted when they repeat the current values.
type ProductPatch struct {
	Code          *string      `json:"code,omitempty"`
	Kind          *ProductKind `json:"kind,omitempty"`
	ContractKind  *ProductKind `json:"contract_kind,omitempty"`
	Name          *string      `json:"name,omitempty"`
	MonthlyRappen *int64       `json:"monthly_rappen,omitempty"`
	OneOffRappen  *int64       `json:"one_off_rappen,omitempty"`
	Includes      *string      `json:"includes,omitempty"`
	Description   *string      `json:"description,omitempty"`
	MinTermMonths *int         `json:"min_term_months,omitempty"`
	NoticeDays    *int         `json:"notice_days,omitempty"`
	Active        *bool        `json:"active,omitempty"`
}

// BundlePatch edits a Kombi bundle. Absent fields stay.
type BundlePatch struct {
	Code           *string       `json:"code,omitempty"`
	Name           *string       `json:"name,omitempty"`
	DiscountRappen *int64        `json:"discount_rappen,omitempty"`
	FreeHardware   *string       `json:"free_hardware,omitempty"`
	Requires       []ProductKind `json:"requires,omitempty"`
	AnyOf          []ProductKind `json:"any_of,omitempty"`
}

// PriceAnnouncementRequest announces a new monthly price of a product.
// EffectiveDate defaults to 30 days after the lifecycle date and
// SpecialCancellationUntil to the effective date.
type PriceAnnouncementRequest struct {
	ProductCode              string `json:"product_code"`
	NewMonthlyRappen         int64  `json:"new_monthly_rappen"`
	EffectiveDate            string `json:"effective_date,omitempty"`
	SpecialCancellationUntil string `json:"special_cancellation_until,omitempty"`
}

type productPayload struct {
	meta
	Product Product `json:"product"`
}

type productArchivePayload struct {
	meta
	Code string `json:"code"`
}

type bundlePayload struct {
	meta
	Bundle Bundle `json:"bundle"`
}

type retentionPayload struct {
	meta
	Offer   RetentionOffer `json:"offer"`
	Removed bool           `json:"removed,omitempty"`
}

type announcePayload struct {
	meta
	Announcement PriceAnnouncement `json:"announcement"`
	CustomerIDs  []string          `json:"customer_ids"`
}

// Catalog returns the live catalog.
func (e *Engine) Catalog() CatalogView {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.st
	v := CatalogView{Products: slices.Clone(st.CatalogProducts), Bundles: slices.Clone(st.CatalogBundles),
		FamilyDiscountPercent: st.FamilyDiscountPercent, RetentionOffers: slices.Clone(st.RetentionOffers),
		PriceAnnouncements: slices.Clone(st.PriceAnnouncements)}
	if v.RetentionOffers == nil {
		v.RetentionOffers = []RetentionOffer{}
	}
	if v.PriceAnnouncements == nil {
		v.PriceAnnouncements = []PriceAnnouncement{}
	}
	return v
}

// validateProduct checks a whole product against the catalog rules.
func validateProduct(cat Catalog, p *Product) error {
	p.Name, p.Description = clean(p.Name, 60), clean(p.Description, 240)
	if p.Name == "" {
		return errf(api.ErrBadRequest, "name is required")
	}
	if p.Description == "" {
		p.Description = p.Name
	}
	if !slices.Contains(productKinds, p.Kind) {
		return errf(api.ErrBadRequest, "kind must be mobile, internet, tv, landline, addon or hardware")
	}
	switch p.Kind {
	case KindHardware:
		p.ContractKind, p.MinTermMonths, p.NoticeDays = "", 0, 0
		if p.MonthlyRappen != 0 {
			return errf(api.ErrBadRequest, "hardware is sold once: monthly_rappen must be 0")
		}
	case KindAddOn:
		if !slices.Contains(coreKinds, p.ContractKind) {
			return errf(api.ErrBadRequest, "an add-on needs contract_kind: mobile, internet, tv or landline")
		}
	default:
		p.ContractKind = p.Kind
	}
	if p.Kind != KindHardware && (p.MonthlyRappen < 1 || p.MonthlyRappen > maxMonthlyRappen) {
		return errf(api.ErrBadRequest, "monthly_rappen must be between 1 and 100000")
	}
	if p.OneOffRappen < 0 || p.OneOffRappen > maxOneOffRappen {
		return errf(api.ErrBadRequest, "one_off_rappen must be between 0 and 500000")
	}
	if p.MinTermMonths < 0 || p.MinTermMonths > maxMinTermMonths {
		return errf(api.ErrBadRequest, "min_term_months must be between 0 and 36")
	}
	if p.NoticeDays < 0 || p.NoticeDays > maxNoticeDays {
		return errf(api.ErrBadRequest, "notice_days must be between 0 and 180")
	}
	if p.Includes = strings.ToLower(strings.TrimSpace(p.Includes)); p.Includes != "" {
		if hw, ok := cat.Product(p.Includes); !ok || hw.Kind != KindHardware || p.Kind == KindHardware {
			return errf(api.ErrBadRequest, "includes must be the code of a hardware product")
		}
	}
	return nil
}

// CreateProduct adds a product to the catalog.
func (e *Engine) CreateProduct(c Caller, in ProductInput) (Product, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return Product{}, err
	}
	cat := e.st.catalog()
	p := Product{Code: strings.ToLower(strings.TrimSpace(in.Code)), Name: in.Name, Kind: in.Kind, ContractKind: in.ContractKind,
		MonthlyRappen: in.MonthlyRappen, OneOffRappen: in.OneOffRappen, Includes: in.Includes, Description: in.Description, Active: true}
	if !catalogCode.MatchString(p.Code) {
		return Product{}, errf(api.ErrBadRequest, "code needs 2 to 40 characters: a-z, 0-9 or underscore, starting with a letter")
	}
	if _, exists := cat.Product(p.Code); exists {
		return Product{}, errf(api.ErrConflict, "a product with this code exists")
	}
	if len(cat.Products) >= maxCatalogProducts {
		return Product{}, errf(api.ErrConflict, "the catalog is full")
	}
	p = p.withDefaults()
	if in.MinTermMonths != nil {
		p.MinTermMonths = *in.MinTermMonths
	}
	if in.NoticeDays != nil {
		p.NoticeDays = *in.NoticeDays
	}
	if in.Active != nil {
		p.Active = *in.Active
	}
	if err := validateProduct(cat, &p); err != nil {
		return Product{}, err
	}
	if _, err := e.write(c, now, api.EventProductSaved, productPayload{meta: metaOf(c), Product: p}); err != nil {
		return Product{}, err
	}
	e.publish(now, api.EventProductSaved, c, "", "", api.EdgeCRMAudit, false)
	return p, nil
}

// UpdateProduct edits a product. A new list price applies to new contracts;
// running contracts keep theirs until a price announcement.
func (e *Engine) UpdateProduct(c Caller, code string, patch ProductPatch) (Product, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return Product{}, err
	}
	cat := e.st.catalog()
	p, ok := cat.Product(code)
	if !ok {
		return Product{}, errf(api.ErrNotFound, "product not found")
	}
	if (patch.Code != nil && !strings.EqualFold(*patch.Code, p.Code)) || (patch.Kind != nil && *patch.Kind != p.Kind) ||
		(patch.ContractKind != nil && *patch.ContractKind != p.ContractKind && p.Kind != KindAddOn) {
		return Product{}, errf(api.ErrBadRequest, "the code and the kind of a product cannot change")
	}
	if patch.ContractKind != nil {
		p.ContractKind = *patch.ContractKind
	}
	if patch.Name != nil {
		p.Name = *patch.Name
	}
	if patch.MonthlyRappen != nil {
		p.MonthlyRappen = *patch.MonthlyRappen
	}
	if patch.OneOffRappen != nil {
		p.OneOffRappen = *patch.OneOffRappen
	}
	if patch.Includes != nil {
		p.Includes = *patch.Includes
	}
	if patch.Description != nil {
		p.Description = *patch.Description
	}
	if patch.MinTermMonths != nil {
		p.MinTermMonths = *patch.MinTermMonths
	}
	if patch.NoticeDays != nil {
		p.NoticeDays = *patch.NoticeDays
	}
	if patch.Active != nil {
		p.Active = *patch.Active
	}
	if err := validateProduct(cat, &p); err != nil {
		return Product{}, err
	}
	if _, err := e.write(c, now, api.EventProductSaved, productPayload{meta: metaOf(c), Product: p}); err != nil {
		return Product{}, err
	}
	e.publish(now, api.EventProductSaved, c, "", "", api.EdgeCRMAudit, false)
	return p, nil
}

// ArchiveProduct takes a product off sale. Contracts that have it go on.
func (e *Engine) ArchiveProduct(c Caller, code string) (Product, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return Product{}, err
	}
	p, ok := e.st.catalog().Product(code)
	if !ok {
		return Product{}, errf(api.ErrNotFound, "product not found")
	}
	if !p.Active {
		return Product{}, errf(api.ErrConflict, "the product is already archived")
	}
	if _, err := e.write(c, now, api.EventProductArchived, productArchivePayload{meta: metaOf(c), Code: p.Code}); err != nil {
		return Product{}, err
	}
	e.publish(now, api.EventProductArchived, c, "", "", api.EdgeCRMAudit, false)
	p.Active = false
	return p, nil
}

// UpdateBundle edits a Kombi bundle: its name, discount, free hardware and
// the kinds it requires.
func (e *Engine) UpdateBundle(c Caller, code string, patch BundlePatch) (Bundle, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return Bundle{}, err
	}
	cat := e.st.catalog()
	b, ok := cat.Bundle(code)
	if !ok {
		return Bundle{}, errf(api.ErrNotFound, "bundle not found")
	}
	b.Requires, b.AnyOf = slices.Clone(b.Requires), slices.Clone(b.AnyOf)
	if patch.Code != nil && !strings.EqualFold(*patch.Code, b.Code) {
		return Bundle{}, errf(api.ErrBadRequest, "the code of a bundle cannot change")
	}
	if patch.Name != nil {
		if b.Name = clean(*patch.Name, 60); b.Name == "" {
			return Bundle{}, errf(api.ErrBadRequest, "name cannot be empty")
		}
	}
	if patch.DiscountRappen != nil {
		if b.DiscountRappen = *patch.DiscountRappen; b.DiscountRappen < 0 || b.DiscountRappen > maxMonthlyRappen {
			return Bundle{}, errf(api.ErrBadRequest, "discount_rappen must be between 0 and 100000")
		}
	}
	if patch.FreeHardware != nil {
		b.FreeHardware = strings.ToLower(strings.TrimSpace(*patch.FreeHardware))
		if hw, ok := cat.Product(b.FreeHardware); b.FreeHardware != "" && (!ok || hw.Kind != KindHardware) {
			return Bundle{}, errf(api.ErrBadRequest, "free_hardware must be the code of a hardware product")
		}
	}
	core := func(kinds []ProductKind) bool {
		return !slices.ContainsFunc(kinds, func(k ProductKind) bool { return !slices.Contains(coreKinds, k) })
	}
	if patch.Requires != nil {
		if len(patch.Requires) == 0 || !core(patch.Requires) {
			return Bundle{}, errf(api.ErrBadRequest, "requires lists at least one of mobile, internet, tv and landline")
		}
		b.Requires = slices.Clone(patch.Requires)
	}
	if patch.AnyOf != nil {
		if !core(patch.AnyOf) {
			return Bundle{}, errf(api.ErrBadRequest, "any_of lists mobile, internet, tv or landline")
		}
		b.AnyOf = slices.Clone(patch.AnyOf)
	}
	if _, err := e.write(c, now, api.EventBundleSaved, bundlePayload{meta: metaOf(c), Bundle: b}); err != nil {
		return Bundle{}, err
	}
	e.publish(now, api.EventBundleSaved, c, "", "", api.EdgeCRMAudit, false)
	return b, nil
}

// SaveRetentionOffer creates a retention offer or replaces the one with the
// same code.
func (e *Engine) SaveRetentionOffer(c Caller, o RetentionOffer) (RetentionOffer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return RetentionOffer{}, err
	}
	o.Code = strings.ToLower(strings.TrimSpace(o.Code))
	if !catalogCode.MatchString(o.Code) {
		return RetentionOffer{}, errf(api.ErrBadRequest, "code needs 2 to 40 characters: a-z, 0-9 or underscore, starting with a letter")
	}
	if o.Name = clean(o.Name, 60); o.Name == "" {
		return RetentionOffer{}, errf(api.ErrBadRequest, "name is required")
	}
	if o.Description = clean(o.Description, 240); o.Description == "" {
		o.Description = o.Name
	}
	if o.DiscountPercent < 0 || o.DiscountPercent > maxRetentionOffer {
		return RetentionOffer{}, errf(api.ErrBadRequest, "discount_percent must be between 0 and 50")
	}
	if o.DurationMonths < 0 || o.DurationMonths > maxMinTermMonths || (o.DiscountPercent > 0 && o.DurationMonths == 0) {
		return RetentionOffer{}, errf(api.ErrBadRequest, "duration_months must be between 1 and 36 for a discount, else 0")
	}
	if o.OneOffCreditRappen < 0 || o.OneOffCreditRappen > maxOneOffRappen {
		return RetentionOffer{}, errf(api.ErrBadRequest, "one_off_credit_rappen must be between 0 and 500000")
	}
	if o.FreeHardware = strings.ToLower(strings.TrimSpace(o.FreeHardware)); o.FreeHardware != "" {
		if hw, ok := e.st.catalog().Product(o.FreeHardware); !ok || hw.Kind != KindHardware {
			return RetentionOffer{}, errf(api.ErrBadRequest, "free_hardware must be the code of a hardware product")
		}
	}
	if e.st.retentionOffer(o.Code) == nil && len(e.st.RetentionOffers) >= maxRetentionOffers {
		return RetentionOffer{}, errf(api.ErrConflict, "too many retention offers")
	}
	if _, err := e.write(c, now, api.EventRetentionSaved, retentionPayload{meta: metaOf(c), Offer: o}); err != nil {
		return RetentionOffer{}, err
	}
	e.publish(now, api.EventRetentionSaved, c, "", "", api.EdgeCRMAudit, false)
	return o, nil
}

// DeleteRetentionOffer removes a retention offer. Contracts it saved keep
// their discount.
func (e *Engine) DeleteRetentionOffer(c Caller, code string) (RetentionOffer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return RetentionOffer{}, err
	}
	o := e.st.retentionOffer(strings.ToLower(strings.TrimSpace(code)))
	if o == nil {
		return RetentionOffer{}, errf(api.ErrNotFound, "retention offer not found")
	}
	gone := *o
	gone.Active = false
	if _, err := e.write(c, now, api.EventRetentionSaved, retentionPayload{meta: metaOf(c), Offer: gone, Removed: true}); err != nil {
		return RetentionOffer{}, err
	}
	e.publish(now, api.EventRetentionSaved, c, "", "", api.EdgeCRMAudit, false)
	return gone, nil
}

// AnnouncePrice changes the monthly price of a product for everyone: the
// list price and every active contract (a retention discount stays on top).
// The customers concerned may cancel free of charge until
// SpecialCancellationUntil. The demo books the new price at once; the
// effective date is what the announcement letter names.
func (e *Engine) AnnouncePrice(c Caller, req PriceAnnouncementRequest) (PriceAnnouncement, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if _, err := e.agentFor(c); err != nil {
		return PriceAnnouncement{}, err
	}
	st := e.st
	p, ok := st.catalog().Product(req.ProductCode)
	if !ok {
		return PriceAnnouncement{}, errf(api.ErrNotFound, "product not found")
	}
	if p.Kind == KindHardware {
		return PriceAnnouncement{}, errf(api.ErrBadRequest, "hardware has no monthly price to announce")
	}
	if req.NewMonthlyRappen < 1 || req.NewMonthlyRappen > maxMonthlyRappen {
		return PriceAnnouncement{}, errf(api.ErrBadRequest, "new_monthly_rappen must be between 1 and 100000")
	}
	if req.NewMonthlyRappen == p.MonthlyRappen {
		return PriceAnnouncement{}, errf(api.ErrConflict, "the product already has this price")
	}
	a := PriceAnnouncement{ProductCode: p.Code, OldMonthlyRappen: p.MonthlyRappen, NewMonthlyRappen: req.NewMonthlyRappen,
		EffectiveDate: strings.TrimSpace(req.EffectiveDate), SpecialCancellationUntil: strings.TrimSpace(req.SpecialCancellationUntil),
		AnnouncedAt: ts(now), ID: fmt.Sprintf("PA-%04d", st.Counters[counterAnnouncement]+1)}
	if a.EffectiveDate == "" {
		a.EffectiveDate = day(parseDay(st.LifecycleDate).AddDate(0, 0, announcementLeadDay))
	}
	if !validDate("2006-01-02", a.EffectiveDate) || a.EffectiveDate < st.LifecycleDate {
		return PriceAnnouncement{}, errf(api.ErrBadRequest, "effective_date must be YYYY-MM-DD, not before the lifecycle date")
	}
	if a.SpecialCancellationUntil == "" {
		a.SpecialCancellationUntil = a.EffectiveDate
	}
	if !validDate("2006-01-02", a.SpecialCancellationUntil) || a.SpecialCancellationUntil < st.LifecycleDate {
		return PriceAnnouncement{}, errf(api.ErrBadRequest, "special_cancellation_until must be YYYY-MM-DD, not before the lifecycle date")
	}
	customers := []string{}
	for _, cu := range st.Customers {
		if slices.ContainsFunc(cu.Contracts, func(k *Contract) bool { return k.Code == p.Code && k.Status == api.ContractStatusActive }) {
			customers = append(customers, cu.ID)
		}
	}
	a.AffectedCustomers = len(customers)
	if _, err := e.write(c, now, api.EventPriceAnnounced, announcePayload{meta: metaOf(c), Announcement: a, CustomerIDs: customers}); err != nil {
		return PriceAnnouncement{}, err
	}
	e.publish(now, api.EventPriceAnnounced, c, "", "", api.EdgeCRMAudit, true)
	return a, nil
}

// --- effects --------------------------------------------------------------

func applyProduct(st *State, p Product) {
	for i := range st.CatalogProducts {
		if st.CatalogProducts[i].Code == p.Code {
			st.CatalogProducts[i] = p
			return
		}
	}
	st.CatalogProducts = append(st.CatalogProducts, p)
}

func applyRetentionOffer(st *State, p retentionPayload) {
	i := slices.IndexFunc(st.RetentionOffers, func(o RetentionOffer) bool { return o.Code == p.Offer.Code })
	switch {
	case p.Removed && i >= 0:
		st.RetentionOffers = slices.Delete(st.RetentionOffers, i, i+1)
	case p.Removed:
	case i >= 0:
		st.RetentionOffers[i] = p.Offer
	default:
		st.RetentionOffers = append(st.RetentionOffers, p.Offer)
	}
}

func applyAnnouncement(st *State, a PriceAnnouncement) {
	for i := range st.CatalogProducts {
		if st.CatalogProducts[i].Code == a.ProductCode {
			st.CatalogProducts[i].MonthlyRappen = a.NewMonthlyRappen
		}
	}
	for _, c := range st.Customers {
		for _, k := range c.Contracts {
			if k.Code != a.ProductCode || k.Status != api.ContractStatusActive {
				continue
			}
			k.MonthlyRappen = discounted(a.NewMonthlyRappen, k.RetentionDiscountPercent)
			k.SpecialCancellationUntil = a.SpecialCancellationUntil
		}
	}
	st.PriceAnnouncements = append(st.PriceAnnouncements, a)
	st.Counters[counterAnnouncement]++
}
