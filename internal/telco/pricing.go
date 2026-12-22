package telco

import (
	"cmp"
	"slices"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Priced is the deterministic price of a set of products.
type Priced struct {
	Lines          []api.QuoteLine
	MonthlyRappen  int64 // after every discount
	OneOffRappen   int64
	DiscountRappen int64 // monthly bundle and family discounts, positive
	Bundle         *Bundle
}

// pricedItem is one subscription to price: a product at the monthly price
// that applies to it (the list price, or what a contract was agreed at).
type pricedItem struct {
	product Product
	monthly int64
	label   string
}

// Price prices product codes: list prices, the best Kombi bundle the core
// products qualify for, the Family Advantage on every further mobile plan,
// and one-off hardware unless a product or the bundle includes it. The same
// codes always give the same lines in the same order.
func (c Catalog) Price(codes []string) (Priced, error) {
	var items []pricedItem
	var hardware []Product
	for _, code := range codes {
		p, ok := c.Product(code)
		if !ok {
			return Priced{}, errf(api.ErrBadRequest, "unknown product code")
		}
		if p.Kind == KindHardware {
			hardware = append(hardware, p)
			continue
		}
		items = append(items, pricedItem{product: p, monthly: p.MonthlyRappen, label: p.Name})
	}
	return c.priceItems(items, hardware), nil
}

// priceItems applies the bundle and family discounts to subscriptions.
func (c Catalog) priceItems(items []pricedItem, hardware []Product) Priced {
	var out Priced
	kinds := map[ProductKind]int{}
	included := map[string]bool{}
	var mobiles []pricedItem
	for _, it := range items {
		out.Lines = append(out.Lines, api.QuoteLine{Label: it.label, MonthlyRappen: it.monthly})
		out.MonthlyRappen += it.monthly
		kinds[it.product.Kind]++
		if it.product.Includes != "" {
			included[it.product.Includes] = true
		}
		if it.product.Kind == KindMobile {
			mobiles = append(mobiles, it)
		}
	}
	for i := range c.Bundles {
		b := c.Bundles[i]
		if b.qualifies(kinds) && (out.Bundle == nil || b.DiscountRappen > out.Bundle.DiscountRappen) {
			out.Bundle = &b
		}
	}
	if b := out.Bundle; b != nil {
		out.Lines = append(out.Lines, api.QuoteLine{Label: b.Name + " discount", MonthlyRappen: -b.DiscountRappen})
		out.DiscountRappen += b.DiscountRappen
		if b.FreeHardware != "" {
			included[b.FreeHardware] = true
			if hw, ok := c.Product(b.FreeHardware); ok {
				out.Lines = append(out.Lines, api.QuoteLine{Label: hw.Name + " free with " + b.Name, MonthlyRappen: 0})
			}
		}
	}
	// Family Advantage: the most expensive plan pays full price.
	slices.SortStableFunc(mobiles, func(a, b pricedItem) int { return cmp.Compare(b.monthly, a.monthly) })
	for _, it := range mobiles[min(1, len(mobiles)):] {
		d := it.monthly * int64(c.FamilyDiscountPercent) / 100
		if d == 0 {
			continue
		}
		out.Lines = append(out.Lines, api.QuoteLine{Label: "Family Advantage on " + it.product.Name, MonthlyRappen: -d})
		out.DiscountRappen += d
	}
	out.MonthlyRappen -= out.DiscountRappen
	for _, h := range hardware {
		if !included[h.Code] {
			out.OneOffRappen += h.OneOffRappen
		}
	}
	return out
}

// Price prices product codes against the seed catalog.
func Price(codes []string) (Priced, error) { return seedCatalog.Price(codes) }

// QuoteCodes is what a customer would have after a change: the current
// product codes, the requested options (internet and TV replace the current
// one, a mobile plan adds a SIM, add-ons are added once) and whatever the
// requested bundle still needs, filled with the entry-level product.
func (c Catalog) QuoteCodes(current []string, bundle string, options []string) ([]string, error) {
	items := slices.Clone(current)
	has := func(kind ProductKind) int {
		for i, code := range items {
			if p, ok := c.Product(code); ok && p.Kind == kind {
				return i
			}
		}
		return -1
	}
	// Subscriptions first, then the bundle's missing kinds, then add-ons, so
	// an add-on may rely on a subscription the bundle brings.
	var addOns []Product
	for _, o := range options {
		p, ok := c.Product(o)
		if !ok {
			return nil, errf(api.ErrBadRequest, "unknown product code")
		}
		if !p.Active {
			return nil, errf(api.ErrBadRequest, "this product is no longer sold")
		}
		if p.Kind == KindAddOn {
			addOns = append(addOns, p)
			continue
		}
		switch p.Kind {
		case KindInternet, KindTV:
			if i := has(p.Kind); i >= 0 {
				items[i] = p.Code
			} else {
				items = append(items, p.Code)
			}
		case KindLandline:
			if !slices.Contains(items, p.Code) {
				items = append(items, p.Code)
			}
		case KindMobile, KindHardware:
			items = append(items, p.Code)
		}
	}
	bundle = strings.TrimSpace(bundle)
	if bundle != "" && !strings.EqualFold(bundle, BundleNone) {
		b, ok := c.Bundle(bundle)
		if !ok {
			return nil, errf(api.ErrBadRequest, "unknown bundle; use kombi_duo, kombi_trio, kombi_quattro or none")
		}
		fill := func(k ProductKind) error {
			code, ok := c.entryLevel(k)
			if !ok {
				return errf(api.ErrConflict, "the bundle needs a "+string(k)+" product, and none is sold")
			}
			items = append(items, code)
			return nil
		}
		for _, k := range b.Requires {
			if has(k) < 0 {
				if err := fill(k); err != nil {
					return nil, err
				}
			}
		}
		if len(b.AnyOf) > 0 && !slices.ContainsFunc(b.AnyOf, func(k ProductKind) bool { return has(k) >= 0 }) {
			if err := fill(b.AnyOf[0]); err != nil {
				return nil, err
			}
		}
	}
	for _, p := range addOns {
		if has(p.ContractKind) < 0 {
			return nil, errf(api.ErrBadRequest, "the option needs a "+string(p.ContractKind)+" subscription")
		}
		if !slices.Contains(items, p.Code) {
			items = append(items, p.Code)
		}
	}
	return items, nil
}

// QuoteCodes is Catalog.QuoteCodes against the seed catalog.
func QuoteCodes(current []string, bundle string, options []string) ([]string, error) {
	return seedCatalog.QuoteCodes(current, bundle, options)
}
