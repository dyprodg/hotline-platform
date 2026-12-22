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

// Price prices product codes: list prices, the best Kombi bundle the core
// products qualify for, the Family Advantage on every further mobile plan,
// and one-off hardware unless a product or the bundle includes it. The same
// codes always give the same lines in the same order.
func Price(codes []string) (Priced, error) {
	var out Priced
	kinds := map[ProductKind]int{}
	included := map[string]bool{}
	var products, hardware, mobiles []Product
	for _, c := range codes {
		p, ok := ProductByCode(c)
		if !ok {
			return Priced{}, errf(api.ErrBadRequest, "unknown product code")
		}
		if p.Kind == KindHardware {
			hardware = append(hardware, p)
			continue
		}
		products = append(products, p)
		kinds[p.Kind]++
		if p.Includes != "" {
			included[p.Includes] = true
		}
		if p.Kind == KindMobile {
			mobiles = append(mobiles, p)
		}
	}
	for _, p := range products {
		out.Lines = append(out.Lines, api.QuoteLine{Label: p.Name, MonthlyRappen: p.MonthlyRappen})
		out.MonthlyRappen += p.MonthlyRappen
	}
	for i := range bundles {
		b := bundles[i]
		if b.qualifies(kinds) && (out.Bundle == nil || b.DiscountRappen > out.Bundle.DiscountRappen) {
			out.Bundle = &b
		}
	}
	if b := out.Bundle; b != nil {
		out.Lines = append(out.Lines, api.QuoteLine{Label: b.Name + " discount", MonthlyRappen: -b.DiscountRappen})
		out.DiscountRappen += b.DiscountRappen
		if b.FreeHardware != "" {
			included[b.FreeHardware] = true
			hw, _ := ProductByCode(b.FreeHardware)
			out.Lines = append(out.Lines, api.QuoteLine{Label: hw.Name + " free with " + b.Name, MonthlyRappen: 0})
		}
	}
	// Family Advantage: the most expensive plan pays full price.
	slices.SortStableFunc(mobiles, func(a, b Product) int { return cmp.Compare(b.MonthlyRappen, a.MonthlyRappen) })
	for _, p := range mobiles[min(1, len(mobiles)):] {
		d := p.MonthlyRappen * FamilyDiscountPercent / 100
		out.Lines = append(out.Lines, api.QuoteLine{Label: "Family Advantage on " + p.Name, MonthlyRappen: -d})
		out.DiscountRappen += d
	}
	out.MonthlyRappen -= out.DiscountRappen
	for _, h := range hardware {
		if !included[h.Code] {
			out.OneOffRappen += h.OneOffRappen
		}
	}
	return out, nil
}

// QuoteCodes is what a customer would have after a change: the current
// product codes, the requested options (internet and TV replace the current
// one, a mobile plan adds a SIM, add-ons are added once) and whatever the
// requested bundle still needs, filled with the entry-level product.
func QuoteCodes(current []string, bundle string, options []string) ([]string, error) {
	items := slices.Clone(current)
	has := func(kind ProductKind) int {
		for i, c := range items {
			if p, ok := ProductByCode(c); ok && p.Kind == kind {
				return i
			}
		}
		return -1
	}
	// Subscriptions first, then the bundle's missing kinds, then add-ons, so
	// an add-on may rely on a subscription the bundle brings.
	var addOns []Product
	for _, o := range options {
		p, ok := ProductByCode(o)
		if !ok {
			return nil, errf(api.ErrBadRequest, "unknown product code")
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
		b, ok := BundleByCode(bundle)
		if !ok {
			return nil, errf(api.ErrBadRequest, "unknown bundle; use kombi_duo, kombi_trio, kombi_quattro or none")
		}
		for _, k := range b.Requires {
			if has(k) < 0 {
				items = append(items, defaultProduct[k])
			}
		}
		if len(b.AnyOf) > 0 && !slices.ContainsFunc(b.AnyOf, func(k ProductKind) bool { return has(k) >= 0 }) {
			items = append(items, defaultProduct[b.AnyOf[0]])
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
