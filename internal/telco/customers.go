package telco

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Onboarding and master data. Contact data stays synthetic even when it is
// typed in: the demo is public, so phone numbers must be +41 00 000 00 xx
// and e-mail addresses must end in example.com.

var (
	syntheticPhone = regexp.MustCompile(`^\+41 00 000 00 \d\d$`)
	syntheticEmail = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,62}@([a-z0-9-]+\.)*example\.com$`)
)

var (
	segments  = []string{"private", "business"}
	languages = []string{"de", "fr", "it", "en"}
	statuses  = []string{api.CustomerStatusActive, api.CustomerStatusSuspended, api.CustomerStatusCancelled}
)

const maxOnboardingProducts = 10

type customerCreatePayload struct {
	meta
	CustomerID string                    `json:"customer_id"`
	Request    api.CustomerCreateRequest `json:"request"`
}

type customerUpdatePayload struct {
	meta
	CustomerID string            `json:"customer_id"`
	Patch      api.CustomerPatch `json:"patch"`
}

// customerView is the customer as master data answers show it: with the
// postcode, which search results leave out.
func customerView(c *Customer) api.Customer {
	v := c.Customer
	v.PostalCode = c.PostalCode
	return v
}

// slug reduces a word to lower-case ASCII letters and digits.
func slug(s string) string {
	s = strings.NewReplacer("ü", "ue", "ö", "oe", "ä", "ae", "é", "e", "è", "e", "ê", "e", "à", "a", "â", "a",
		"ç", "c", "ô", "o", "î", "i", "ù", "u", "ì", "i", "ò", "o").Replace(strings.ToLower(s))
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, s)
}

// syntheticContact makes up the e-mail address of a new customer.
func syntheticContact(name, segment, num string) string {
	var words []string
	for _, w := range strings.Fields(name) {
		if s := slug(w); s != "" {
			words = append(words, s)
		}
	}
	switch {
	case len(words) == 0:
		return "customer" + num + "@example.com"
	case segment == "business":
		return "info@" + strings.Join(words[:min(2, len(words))], "-") + ".example.com"
	case len(words) == 1:
		return words[0] + "@example.com"
	}
	return words[0] + "." + words[len(words)-1] + "@example.com"
}

func cleanName(s string) (string, bool) {
	s = clean(s, 80)
	return s, len([]rune(s)) >= 2 && strings.IndexFunc(s, unicode.IsLetter) >= 0
}

// validateOnboarding checks the products of a new customer against the
// catalog and the coverage at their address.
func validateOnboarding(cat Catalog, cov api.Coverage, codes []string) ([]string, error) {
	if len(codes) == 0 || len(codes) > maxOnboardingProducts {
		return nil, errf(api.ErrBadRequest, "a new customer needs 1 to 10 products")
	}
	kinds := map[ProductKind]int{}
	var out []string
	var addOns []Product
	for _, code := range codes {
		p, ok := cat.Product(code)
		switch {
		case !ok:
			return nil, errf(api.ErrBadRequest, "unknown product code")
		case !p.Active:
			return nil, errf(api.ErrBadRequest, "this product is no longer sold")
		case p.Kind == KindHardware:
			return nil, errf(api.ErrBadRequest, "hardware comes with its subscription; list subscriptions and options only")
		case slices.Contains(out, p.Code) && p.Kind != KindMobile:
			return nil, errf(api.ErrBadRequest, "only mobile plans can be ordered more than once")
		}
		out = append(out, p.Code)
		if p.Kind == KindAddOn {
			addOns = append(addOns, p)
			continue
		}
		kinds[p.Kind]++
		if p.Kind != KindMobile && kinds[p.Kind] > 1 {
			return nil, errf(api.ErrBadRequest, "a customer has one internet, one TV and one landline subscription at most")
		}
		if p.Kind == KindInternet && !covers(cov, p.Code) {
			rec, _ := cat.Product(cov.RecommendedProduct)
			return nil, errf(api.ErrConflict, p.Name+" is not available at this postcode; the coverage check recommends "+rec.Name)
		}
	}
	for _, p := range addOns {
		if kinds[p.ContractKind] == 0 {
			return nil, errf(api.ErrBadRequest, "the option needs a "+string(p.ContractKind)+" subscription")
		}
	}
	return out, nil
}

// CreateCustomer onboards a customer: the next customer number, a contract
// and a device per product and the first invoice. Internet products must be
// available at the address.
func (e *Engine) CreateCustomer(c Caller, req api.CustomerCreateRequest) (api.CustomerOverview, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.CustomerOverview{}, err
	}
	var ok bool
	if req.Name, ok = cleanName(req.Name); !ok {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "name needs at least two characters")
	}
	if !slices.Contains(segments, req.Segment) {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "segment must be private or business")
	}
	if !slices.Contains(languages, req.Language) {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "language must be de, fr, it or en")
	}
	if req.Street = clean(req.Street, 80); req.Street == "" {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "street is required")
	}
	cov, err := CheckCoverage(req.PostalCode)
	if err != nil {
		return api.CustomerOverview{}, err
	}
	req.PostalCode = cov.PostalCode
	if req.City = clean(req.City, 60); req.City == "" {
		req.City = cov.City
	}
	birth, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(req.BirthDate), Zurich)
	if err != nil || birth.Year() < 1900 || !birth.Before(parseDay(e.st.LifecycleDate)) {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "birth_date must be a past date as YYYY-MM-DD")
	}
	req.BirthDate = day(birth)
	next := e.st.Counters[counterCustomer] + 1
	num := fmt.Sprint(next)
	if req.Phone = strings.TrimSpace(req.Phone); req.Phone == "" {
		req.Phone = "+41 00 000 00 " + num[len(num)-2:]
	} else if !syntheticPhone.MatchString(req.Phone) {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "the demo stores synthetic numbers only: use +41 00 000 00 xx or leave phone empty")
	}
	if req.Email = strings.ToLower(strings.TrimSpace(req.Email)); req.Email == "" {
		req.Email = syntheticContact(req.Name, req.Segment, num)
	} else if !syntheticEmail.MatchString(req.Email) {
		return api.CustomerOverview{}, errf(api.ErrBadRequest, "the demo stores synthetic addresses only: use an example.com address or leave email empty")
	}
	if req.Products, err = validateOnboarding(e.st.catalog(), cov, req.Products); err != nil {
		return api.CustomerOverview{}, err
	}
	id := "C-" + num
	if _, err := e.write(c, now, api.EventCustomerCreated, customerCreatePayload{meta: metaOf(c), CustomerID: id, Request: req}); err != nil {
		return api.CustomerOverview{}, err
	}
	e.publish(now, api.EventCustomerCreated, c, id, "", api.EdgeAgentCRM, false)
	ov := e.overviewOf(e.st.customer(id))
	ov.Coverage = &cov
	return ov, nil
}

// provisionCustomer adds a validated new customer to the state.
func provisionCustomer(st *State, id string, req api.CustomerCreateRequest, at string) {
	cat := st.catalog()
	num := strings.TrimPrefix(id, "C-")
	c := &Customer{
		Customer: api.Customer{
			ID: id, Name: req.Name, Segment: req.Segment, Language: req.Language, City: req.City,
			Phone: req.Phone, Email: req.Email, IBAN: "CH00 0000 0000 0000 " + num + " X",
			Status: api.CustomerStatusActive, CustomerSince: st.LifecycleDate, Street: req.Street,
		},
		PostalCode: req.PostalCode, BirthDate: req.BirthDate,
		Contracts: []*Contract{}, Devices: []*Device{}, Invoices: []*api.Invoice{},
	}
	start := parseDay(st.LifecycleDate)
	sims := 0
	for _, code := range req.Products {
		p, ok := cat.Product(code)
		if !ok {
			continue
		}
		k := &Contract{Contract: api.Contract{
			ID: st.nextContractID(), CustomerID: id, Product: p.Name, Kind: string(p.ContractKind),
			Status: api.ContractStatusActive, StartDate: st.LifecycleDate,
			MinTermEnd:    day(start.AddDate(0, p.MinTermMonths, -1)),
			MonthlyRappen: p.MonthlyRappen, Code: p.Code, NoticeDays: p.NoticeDays,
		}}
		c.Contracts = append(c.Contracts, k)
		var dev *Device
		switch p.Kind {
		case KindInternet:
			hw, _ := cat.Product(p.Includes)
			dev = &Device{Device: api.Device{Kind: "router", Model: hw.Name}, Telemetry: Telemetry{
				WiFiChannel: 36, WiFiNeighbours: 4, ProvisionedMbit: mbit(p.Code), ContractMbit: mbit(p.Code)}}
			switch p.Includes {
			case HWFiberBoxPro:
				dev.Firmware, dev.Telemetry.LatestFirmware, dev.Telemetry.RxDBmTenths = "7.1.0", "7.1.0", -188
			case HWFiberBox6:
				dev.Firmware, dev.Telemetry.LatestFirmware, dev.Telemetry.RxDBmTenths = "6.4.2", "6.4.2", -194
			default:
				dev.Firmware, dev.Telemetry.LatestFirmware = "3.2.5", "3.2.5"
			}
			if dev.Model == "" {
				dev.Model = "Router"
			}
		case KindTV:
			dev = &Device{Device: api.Device{Kind: "tv_box", Model: hardwareModel(HWTVBox4K), Firmware: "4.0.9"},
				Telemetry: Telemetry{LatestFirmware: "4.0.9"}}
		case KindMobile:
			dev = &Device{Device: api.Device{Kind: "sim", Model: "eSIM 5G", Firmware: "ICCID …" + num + fmt.Sprint(sims)},
				Telemetry: Telemetry{Network: "5G"}}
			sims++
		case KindLandline, KindAddOn, KindHardware:
		}
		if dev != nil {
			dev.ID = st.nextDeviceID()
			dev.CustomerID, dev.Status, dev.LastSeen, dev.Faults, dev.ContractID = id, api.DeviceStatusOnline, at, []string{}, k.ID
			c.Devices = append(c.Devices, dev)
		}
	}
	period := st.LifecycleDate[:7]
	c.Invoices = append(c.Invoices, newInvoice("R-"+period+"-"+num, id, period, api.InvoiceOpen, lastDay(period),
		quoteItems(c.priced(cat).Lines), 0))
	st.Customers = append(st.Customers, c)
	st.Counters[counterCustomer]++
}

// UpdateCustomer edits master data. A new postcode runs the coverage check:
// the answer carries the coverage at the new address and a warning when the
// customer's internet product does not reach it.
func (e *Engine) UpdateCustomer(c Caller, customerID string, patch api.CustomerPatch) (api.CustomerUpdateResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.CustomerUpdateResult{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return api.CustomerUpdateResult{}, err
	}
	bad := func(msg string) (api.CustomerUpdateResult, error) {
		return api.CustomerUpdateResult{}, errf(api.ErrBadRequest, msg)
	}
	if patch == (api.CustomerPatch{}) {
		return bad("nothing to change")
	}
	if patch.Name != nil {
		name, ok := cleanName(*patch.Name)
		if !ok {
			return bad("name needs at least two characters")
		}
		patch.Name = &name
	}
	if patch.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*patch.Email))
		if !syntheticEmail.MatchString(email) {
			return bad("the demo stores synthetic addresses only: use an example.com address")
		}
		patch.Email = &email
	}
	if patch.Phone != nil {
		phone := strings.TrimSpace(*patch.Phone)
		if !syntheticPhone.MatchString(phone) {
			return bad("the demo stores synthetic numbers only: use +41 00 000 00 xx")
		}
		patch.Phone = &phone
	}
	if patch.Language != nil && !slices.Contains(languages, *patch.Language) {
		return bad("language must be de, fr, it or en")
	}
	if patch.Segment != nil && !slices.Contains(segments, *patch.Segment) {
		return bad("segment must be private or business")
	}
	if patch.Status != nil && !slices.Contains(statuses, *patch.Status) {
		return bad("status must be active, suspended or cancelled")
	}
	if patch.Street != nil {
		street := clean(*patch.Street, 80)
		if street == "" {
			return bad("street cannot be empty")
		}
		patch.Street = &street
	}
	if patch.City != nil {
		city := clean(*patch.City, 60)
		if city == "" {
			return bad("city cannot be empty")
		}
		patch.City = &city
	}
	moved := false
	if patch.PostalCode != nil {
		cov, err := CheckCoverage(*patch.PostalCode)
		if err != nil {
			return api.CustomerUpdateResult{}, err
		}
		patch.PostalCode = &cov.PostalCode
		moved = cov.PostalCode != cu.PostalCode
		// A move to a place the demo knows brings its name along.
		if city, known := cityOf[cov.PostalCode]; moved && known && patch.City == nil {
			patch.City = &city
		}
	}
	if _, err := e.write(c, now, api.EventCustomerUpdated, customerUpdatePayload{meta: metaOf(c), CustomerID: cu.ID, Patch: patch}); err != nil {
		return api.CustomerUpdateResult{}, err
	}
	e.publish(now, api.EventCustomerUpdated, c, cu.ID, "", api.EdgeAgentCRM, false)
	res := api.CustomerUpdateResult{Customer: customerView(cu)}
	res.Coverage, _ = CheckCoverage(cu.PostalCode)
	if moved {
		res.MoveWarning = moveWarning(e.st.catalog(), cu, res.Coverage)
	}
	return res, nil
}

// moveWarning says which internet product does not reach the new address.
func moveWarning(cat Catalog, cu *Customer, cov api.Coverage) string {
	for _, k := range cu.Contracts {
		p, ok := cat.Product(k.Code)
		if !ok || p.Kind != KindInternet || !inService(k.Status) || covers(cov, k.Code) {
			continue
		}
		rec, _ := cat.Product(cov.RecommendedProduct)
		return fmt.Sprintf("%s is not available at %s %s; the coverage check recommends %s. Offer a plan change before the move.",
			p.Name, cov.PostalCode, cov.City, rec.Name)
	}
	return ""
}

// applyCustomerPatch writes the edited fields.
func applyCustomerPatch(c *Customer, p api.CustomerPatch) {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&c.Name, p.Name)
	set(&c.Email, p.Email)
	set(&c.Phone, p.Phone)
	set(&c.Language, p.Language)
	set(&c.Segment, p.Segment)
	set(&c.Street, p.Street)
	set(&c.PostalCode, p.PostalCode)
	set(&c.City, p.City)
	set(&c.Status, p.Status)
}
