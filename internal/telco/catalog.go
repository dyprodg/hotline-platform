package telco

import (
	"slices"
	"strings"
)

// ProductKind groups the catalog.
type ProductKind string

// Product kinds. Mobile, internet, TV and landline are the core kinds a Kombi
// bundle is built from; add-ons attach to one of them; hardware is sold once.
const (
	KindMobile   ProductKind = "mobile"
	KindInternet ProductKind = "internet"
	KindTV       ProductKind = "tv"
	KindLandline ProductKind = "landline"
	KindAddOn    ProductKind = "addon"
	KindHardware ProductKind = "hardware"
)

// Product is one catalog entry of HelvetiaTel AG. Prices are list prices
// including VAT, in Rappen.
type Product struct {
	Code          string      `json:"code"`
	Name          string      `json:"name"`
	Kind          ProductKind `json:"kind"`
	ContractKind  ProductKind `json:"contract_kind"` // the contract kind it is booked as (add-ons: their parent)
	MonthlyRappen int64       `json:"monthly_rappen"`
	OneOffRappen  int64       `json:"one_off_rappen"`
	Includes      string      `json:"includes,omitempty"` // hardware code that comes with the product
	Description   string      `json:"description"`
}

// Hardware codes.
const (
	HWFiberBoxPro = "hw_fiberbox_pro"
	HWFiberBox6   = "hw_fiberbox_6"
	HW5GHomeBox   = "hw_5g_homebox"
	HWTVBox4K     = "hw_tvbox_4k"
	HWMeshPod     = "hw_mesh_pod"
)

// Product codes the engine refers to directly.
const (
	ProductMobileStart    = "mobile_start"
	ProductMobilePlus5G   = "mobile_plus_5g"
	ProductMobileEurope5G = "mobile_europe_5g"
	ProductMobileWorldPro = "mobile_world_pro"
	ProductRoamingEurope  = "addon_roaming_europe"
	ProductMultiSIM       = "addon_multisim"
	ProductFiber1G        = "fiber_1g"
	ProductFiber10G       = "fiber_10g"
	Product5GHome         = "home_5g"
	ProductTVBasic        = "tv_basic"
	ProductTVPlus4K       = "tv_plus_4k"
	ProductTVCinemaSports = "tv_cinema_sports"
	ProductTVReplay       = "tv_replay"
	ProductExtraTVBox     = "tv_extra_box"
	ProductLandline       = "landline"
)

var catalog = []Product{
	{Code: ProductMobileStart, Name: "Mobile Start", Kind: KindMobile, ContractKind: KindMobile, MonthlyRappen: 2900,
		Description: "Unlimited calls and SMS in Switzerland, 10 GB data at 4G speed."},
	{Code: ProductMobilePlus5G, Name: "Mobile Plus 5G", Kind: KindMobile, ContractKind: KindMobile, MonthlyRappen: 4900,
		Description: "Unlimited calls, SMS and 5G data in Switzerland."},
	{Code: ProductMobileEurope5G, Name: "Mobile Europe 5G", Kind: KindMobile, ContractKind: KindMobile, MonthlyRappen: 6900,
		Description: "Unlimited in Switzerland, 40 GB data and 1000 minutes in the EU and UK."},
	{Code: ProductMobileWorldPro, Name: "Mobile World Pro", Kind: KindMobile, ContractKind: KindMobile, MonthlyRappen: 9900,
		Description: "Unlimited in Switzerland and Europe, 15 GB data in 60 further countries."},
	{Code: ProductRoamingEurope, Name: "Roaming Europe 10 GB", Kind: KindAddOn, ContractKind: KindMobile, MonthlyRappen: 1500,
		Description: "10 GB data and 300 minutes per month in the EU and UK; lifts a roaming bar."},
	{Code: ProductMultiSIM, Name: "MultiSIM", Kind: KindAddOn, ContractKind: KindMobile, MonthlyRappen: 1000,
		Description: "A second SIM or eSIM on the same number, for a watch or tablet."},
	{Code: ProductFiber1G, Name: "Fiber 1G", Kind: KindInternet, ContractKind: KindInternet, MonthlyRappen: 5900, Includes: HWFiberBox6,
		Description: "Fibre internet, 1 Gbit/s down and up, FiberBox 6 included."},
	{Code: ProductFiber10G, Name: "Fiber 10G", Kind: KindInternet, ContractKind: KindInternet, MonthlyRappen: 7900, Includes: HWFiberBoxPro,
		Description: "Fibre internet, 10 Gbit/s down and up, FiberBox Pro Wi-Fi 7 included."},
	{Code: Product5GHome, Name: "5G Home", Kind: KindInternet, ContractKind: KindInternet, MonthlyRappen: 4900, Includes: HW5GHomeBox,
		Description: "Home internet over 5G, up to 1 Gbit/s, 5G HomeBox included."},
	{Code: ProductTVBasic, Name: "TV Basic", Kind: KindTV, ContractKind: KindTV, MonthlyRappen: 1500, Includes: HWTVBox4K,
		Description: "200 channels, 7-day replay, TV-Box 4K HDR included."},
	{Code: ProductTVPlus4K, Name: "TV Plus 4K", Kind: KindTV, ContractKind: KindTV, MonthlyRappen: 2900, Includes: HWTVBox4K,
		Description: "300 channels, 60 in 4K, 7-day replay and 500 hours of recordings."},
	{Code: ProductTVCinemaSports, Name: "TV Cinema & Sports", Kind: KindAddOn, ContractKind: KindTV, MonthlyRappen: 2500,
		Description: "Premium films and live football and ice hockey."},
	{Code: ProductTVReplay, Name: "TV Replay Plus", Kind: KindAddOn, ContractKind: KindTV, MonthlyRappen: 500,
		Description: "Replay extended to 30 days."},
	{Code: ProductExtraTVBox, Name: "Extra TV-Box", Kind: KindAddOn, ContractKind: KindTV, MonthlyRappen: 700,
		Description: "A second TV-Box 4K HDR for another room."},
	{Code: ProductLandline, Name: "Landline Flat", Kind: KindLandline, ContractKind: KindLandline, MonthlyRappen: 1000,
		Description: "Unlimited calls to Swiss fixed and mobile numbers."},
	{Code: HWFiberBoxPro, Name: "FiberBox Pro Wi-Fi 7", Kind: KindHardware, OneOffRappen: 24900,
		Description: "Fibre router with Wi-Fi 7 and a 10 Gbit/s port."},
	{Code: HWFiberBox6, Name: "FiberBox 6", Kind: KindHardware, OneOffRappen: 14900,
		Description: "Fibre router with Wi-Fi 6."},
	{Code: HW5GHomeBox, Name: "5G HomeBox", Kind: KindHardware, OneOffRappen: 19900,
		Description: "5G indoor router with Wi-Fi 6."},
	{Code: HWTVBox4K, Name: "TV-Box 4K HDR", Kind: KindHardware, OneOffRappen: 9900,
		Description: "TV receiver with 4K HDR and voice remote."},
	{Code: HWMeshPod, Name: "Wi-Fi 7 Mesh Pod", Kind: KindHardware, OneOffRappen: 12900,
		Description: "Extends the home Wi-Fi; free with Kombi Trio and Quattro."},
}

// Products returns the catalog in display order.
func Products() []Product { return slices.Clone(catalog) }

// ProductByCode finds a product by code, case-insensitively.
func ProductByCode(code string) (Product, bool) {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, p := range catalog {
		if p.Code == code {
			return p, true
		}
	}
	return Product{}, false
}

// Bundle is a Kombi discount. Bundles are not products: the pricing engine
// applies the best one the core products qualify for.
type Bundle struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	DiscountRappen int64  `json:"discount_rappen"` // monthly
	FreeHardware   string `json:"free_hardware,omitempty"`
	// Requires lists the core kinds the bundle needs; AnyOf, when set, needs
	// at least one more of these kinds on top.
	Requires []ProductKind `json:"requires"`
	AnyOf    []ProductKind `json:"any_of,omitempty"`
}

// Bundle codes.
const (
	BundleNone    = "none"
	BundleDuo     = "kombi_duo"
	BundleTrio    = "kombi_trio"
	BundleQuattro = "kombi_quattro"
)

// FamilyDiscountPercent is the Family Advantage: every mobile plan after the
// most expensive one costs this much less.
const FamilyDiscountPercent = 20

var bundles = []Bundle{
	{Code: BundleDuo, Name: "Kombi Duo", DiscountRappen: 1500,
		Requires: []ProductKind{KindInternet}, AnyOf: []ProductKind{KindMobile, KindTV}},
	{Code: BundleTrio, Name: "Kombi Trio", DiscountRappen: 2500, FreeHardware: HWMeshPod,
		Requires: []ProductKind{KindInternet, KindTV, KindMobile}},
	{Code: BundleQuattro, Name: "Kombi Quattro", DiscountRappen: 3000, FreeHardware: HWMeshPod,
		Requires: []ProductKind{KindInternet, KindTV, KindMobile, KindLandline}},
}

// Bundles returns the Kombi bundles, smallest first.
func Bundles() []Bundle { return slices.Clone(bundles) }

// BundleByCode accepts a code ("kombi_trio") or a name ("Kombi Trio").
func BundleByCode(s string) (Bundle, bool) {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "_")
	for _, b := range bundles {
		if b.Code == s {
			return b, true
		}
	}
	return Bundle{}, false
}

// qualifies reports whether a set of core kinds earns the bundle.
func (b Bundle) qualifies(kinds map[ProductKind]int) bool {
	for _, k := range b.Requires {
		if kinds[k] == 0 {
			return false
		}
	}
	if len(b.AnyOf) == 0 {
		return true
	}
	for _, k := range b.AnyOf {
		if kinds[k] > 0 {
			return true
		}
	}
	return false
}

// defaultProduct is what a quote adds when a bundle needs a missing kind.
var defaultProduct = map[ProductKind]string{
	KindInternet: ProductFiber1G,
	KindTV:       ProductTVBasic,
	KindMobile:   ProductMobileStart,
	KindLandline: ProductLandline,
}
