package telco

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Error is a refusal with a contract error code. Its message is fixed text
// and never echoes input.
type Error struct {
	Code api.ErrorCode
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func errf(code api.ErrorCode, msg string) error { return &Error{Code: code, Msg: msg} }

// CodeOf returns the error code of err, ErrInternal for foreign errors.
func CodeOf(err error) api.ErrorCode {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return api.ErrInternal
}

// Customer is the full record behind api.Customer, including what the
// caller must know to be verified.
type Customer struct {
	api.Customer
	PostalCode          string         `json:"postal_code"`
	BirthDate           string         `json:"birth_date"`
	Contracts           []*Contract    `json:"contracts"`
	Devices             []*Device      `json:"devices"`
	Invoices            []*api.Invoice `json:"invoices"`
	CreditRappen        int64          `json:"credit_rappen"` // granted, not yet set off against an invoice
	FailedVerifications int            `json:"failed_verifications"`
	LastFailedAt        string         `json:"last_failed_at,omitempty"`
}

// Contract is a subscription. Its catalog code is api.Contract.Code.
type Contract struct {
	api.Contract
}

// Telemetry is the simulated state a diagnosis reads.
type Telemetry struct {
	RxDBmTenths     int    `json:"rx_dbm_tenths,omitempty"` // optical receive level, fibre only
	WiFiChannel     int    `json:"wifi_channel,omitempty"`
	WiFiNeighbours  int    `json:"wifi_neighbours,omitempty"`
	StallsLastHour  int    `json:"stalls_last_hour,omitempty"`
	LatestFirmware  string `json:"latest_firmware,omitempty"`
	ProvisionedMbit int    `json:"provisioned_mbit,omitempty"`
	ContractMbit    int    `json:"contract_mbit,omitempty"`
	Network         string `json:"network,omitempty"` // SIMs: 5G | 4G
}

// Device is customer premises equipment or a SIM with its faults.
type Device struct {
	api.Device
	Telemetry Telemetry `json:"telemetry"`
	Faults    []string  `json:"faults"`
}

// User is a dashboard account with its password hash. The hash never leaves
// the engine: every API answers with the embedded api.UserAccount only.
type User struct {
	api.UserAccount
	PasswordHash string `json:"password_hash,omitempty"` // Argon2id, PHC format; empty: cannot sign in
}

// Change is a change request and what became of it.
type Change struct {
	Draft     api.ChangeDraft   `json:"draft"`
	Request   api.ChangeRequest `json:"request"`
	Actor     string            `json:"actor"`
	Status    string            `json:"status"` // draft | escalated | denied | confirmed | approved | rejected
	ReceiptID string            `json:"receipt_id,omitempty"`
}

// Verification binds a verified caller to a customer and an agent for a
// while. It is stored under the SHA-256 of its id, never the id itself.
type Verification struct {
	CustomerID string `json:"customer_id"`
	Agent      string `json:"agent"`
	ExpiresAt  string `json:"expires_at"`
}

// State is everything the CRM knows. It is folded from the seed and the
// journal and never changed except by apply.
type State struct {
	Customers     []*Customer              `json:"customers"`
	Agents        []*api.AgentProfile      `json:"agents"`
	Cases         []*api.SecondLevelCase   `json:"cases"`
	Changes       map[string]*Change       `json:"changes"`
	Verifications map[string]*Verification `json:"verifications"`
	Counters      map[string]int64         `json:"counters"`

	// Users are the accounts crm-service keeps (v3).
	Users []*User `json:"users"`
	// The editable catalog (v3).
	CatalogProducts       []Product           `json:"catalog_products"`
	CatalogBundles        []Bundle            `json:"catalog_bundles"`
	FamilyDiscountPercent int                 `json:"family_discount_percent"`
	RetentionOffers       []RetentionOffer    `json:"retention_offers"`
	PriceAnnouncements    []PriceAnnouncement `json:"price_announcements"`
	// LifecycleDate is the business date of the contract lifecycle
	// (YYYY-MM-DD). It starts on the seed day and only moves when advanced.
	LifecycleDate string `json:"lifecycle_date"`
}

// Counter names.
const (
	counterChange       = "change"
	counterCase         = "case"
	counterReceipt      = "receipt"
	counterContract     = "contract"
	counterDevice       = "device"
	counterCustomer     = "customer"
	counterInvoice      = "invoice"
	counterAnnouncement = "announcement"
)

// clone deep-copies the state. The state is small (30 customers), so a JSON
// round trip is cheap and cannot forget a field.
func (s *State) clone() *State {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err) // plain data; cannot fail
	}
	var c State
	if err := json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	if c.Changes == nil {
		c.Changes = map[string]*Change{}
	}
	if c.Verifications == nil {
		c.Verifications = map[string]*Verification{}
	}
	return &c
}

func (s *State) customer(id string) *Customer {
	for _, c := range s.Customers {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (s *State) agent(id string) *api.AgentProfile {
	for _, a := range s.Agents {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (s *State) caseByID(id string) *api.SecondLevelCase {
	for _, c := range s.Cases {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (c *Customer) device(id string) *Device {
	for _, d := range c.Devices {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// catalog is the live catalog as the pricing engine reads it.
func (s *State) catalog() Catalog {
	return Catalog{Products: s.CatalogProducts, Bundles: s.CatalogBundles, FamilyDiscountPercent: s.FamilyDiscountPercent}
}

func (s *State) user(name string) *User {
	for _, u := range s.Users {
		if u.Username == name {
			return u
		}
	}
	return nil
}

func (s *State) retentionOffer(code string) *RetentionOffer {
	for i := range s.RetentionOffers {
		if s.RetentionOffers[i].Code == code {
			return &s.RetentionOffers[i]
		}
	}
	return nil
}

// nextContractID and nextDeviceID count on from the last id and skip ids
// already in use, so the two id ranges of the seed can never collide.
func (s *State) nextContractID() string {
	for {
		s.Counters[counterContract]++
		id := fmt.Sprintf("K-%d", s.Counters[counterContract])
		if !slices.ContainsFunc(s.Customers, func(c *Customer) bool { return c.contract(id) != nil }) {
			return id
		}
	}
}

func (s *State) nextDeviceID() string {
	for {
		s.Counters[counterDevice]++
		id := fmt.Sprintf("D-%d", s.Counters[counterDevice])
		if !slices.ContainsFunc(s.Customers, func(c *Customer) bool { return c.device(id) != nil }) {
			return id
		}
	}
}

func (c *Customer) contract(id string) *Contract {
	for _, k := range c.Contracts {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func (c *Customer) invoice(id string) *api.Invoice {
	for _, inv := range c.Invoices {
		if inv.ID == id {
			return inv
		}
	}
	return nil
}

// inService reports whether a contract is still delivered and billed: an
// active one, and one under notice until its effective date.
func inService(status string) bool {
	return status == api.ContractStatusActive || status == api.ContractStatusPendingCancellation ||
		status == api.ContractStatusEnding
}

// underNotice reports whether a contract waits for its termination.
func underNotice(status string) bool {
	return status == api.ContractStatusPendingCancellation || status == api.ContractStatusEnding
}

// activeCodes are the catalog codes of the active contracts: what the
// customer keeps, the base of quotes and changes.
func (c *Customer) activeCodes() []string {
	var codes []string
	for _, k := range c.Contracts {
		if k.Status == api.ContractStatusActive {
			codes = append(codes, k.Code)
		}
	}
	return codes
}

// priced prices what the customer pays today: every contract in service at
// its agreed monthly price (a retention offer lowers it), with the Kombi
// bundle and the Family Advantage of the live catalog.
func (c *Customer) priced(cat Catalog) Priced {
	var items []pricedItem
	for _, k := range c.Contracts {
		if !inService(k.Status) {
			continue
		}
		p, ok := cat.Product(k.Code)
		if !ok {
			p = Product{Code: k.Code, Name: k.Product, Kind: ProductKind(k.Kind), ContractKind: ProductKind(k.Kind)}
		}
		label := p.Name
		if k.RetentionDiscountPercent > 0 {
			label += fmt.Sprintf(" (retention offer, %d %% off)", k.RetentionDiscountPercent)
		}
		items = append(items, pricedItem{product: p, monthly: k.MonthlyRappen, label: label})
	}
	return cat.priceItems(items, nil)
}

// bundle summarises the Kombi bundle of the contracts in service.
func (c *Customer) bundle(cat Catalog) *api.BundleSummary {
	p := c.priced(cat)
	if p.Bundle == nil {
		return nil
	}
	b := &api.BundleSummary{Name: p.Bundle.Name, MonthlyRappen: p.MonthlyRappen, DiscountRappen: p.DiscountRappen, Components: []string{}}
	for _, k := range c.Contracts {
		if inService(k.Status) && slices.Contains([]string{"mobile", "internet", "tv", "landline"}, k.Kind) {
			if prod, ok := cat.Product(k.Code); ok && prod.Kind != KindAddOn {
				b.Components = append(b.Components, k.ID)
			}
		}
	}
	return b
}

// pending counts the cases waiting for level 2.
func (s *State) pending() int {
	n := 0
	for _, c := range s.Cases {
		if c.Status == api.CaseStatusPendingL2 {
			n++
		}
	}
	return n
}
