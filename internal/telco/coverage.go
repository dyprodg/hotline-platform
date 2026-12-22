package telco

import (
	"strings"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Coverage is the simulated network footprint of HelvetiaTel AG by Swiss
// postcode. It is a model, not a map: cities have 10 Gbit/s fibre, towns
// 1 Gbit/s fibre, and the Alpine valleys are served by 5G Home only.

// Coverage tiers.
const (
	tierFiber10G = iota
	tierFiber1G
	tier5GOnly
)

// ruralPrefixes are the Alpine and rural areas without fibre. They are
// checked first, so 38xx (Berner Oberland) wins over the urban 3xxx.
var ruralPrefixes = []string{"7", "39", "64", "38"}

// urbanPrefixes are the agglomerations with 10 Gbit/s fibre.
var urbanPrefixes = []string{"8", "3", "4", "12", "10", "60", "63", "69", "90"}

// cityOf names the places the demo knows by postcode.
var cityOf = map[string]string{
	"1000": "Lausanne", "1003": "Lausanne", "1200": "Genève", "1203": "Genève", "1205": "Genève",
	"1700": "Fribourg", "1950": "Sion", "2000": "Neuchâtel", "2500": "Biel/Bienne", "3000": "Bern",
	"3007": "Bern", "3011": "Bern", "3013": "Bern", "3600": "Thun", "3800": "Interlaken",
	"3900": "Brig", "3920": "Zermatt", "4000": "Basel", "4051": "Basel", "4055": "Basel",
	"4057": "Basel", "5000": "Aarau", "6000": "Luzern", "6003": "Luzern", "6004": "Luzern",
	"6005": "Luzern", "6300": "Zug", "6302": "Zug", "6460": "Altdorf", "6500": "Bellinzona",
	"6600": "Locarno", "6900": "Lugano", "7000": "Chur", "7270": "Davos Platz", "7500": "St. Moritz",
	"8000": "Zürich", "8004": "Zürich", "8005": "Zürich", "8037": "Zürich", "8048": "Zürich",
	"8400": "Winterthur", "8200": "Schaffhausen", "9000": "St. Gallen",
}

// regionOf names the region of a postcode the demo has no city for.
var regionOf = []struct{ prefix, name string }{
	{"38", "Berner Oberland"}, {"39", "Oberwallis"}, {"64", "Uri and Schwyz"},
	{"65", "Ticino"}, {"66", "Ticino"}, {"67", "Ticino"}, {"68", "Ticino"}, {"69", "Ticino"},
	{"1", "Romandie"}, {"2", "Jura and Three Lakes"}, {"3", "Bern region"}, {"4", "Basel region"},
	{"5", "Aargau"}, {"6", "Central Switzerland"}, {"7", "Graubünden"}, {"8", "Zürich region"},
	{"9", "Eastern Switzerland"},
}

func hasPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// validPostalCode reports whether s is a Swiss postcode: four digits from
// 1000 to 9999.
func validPostalCode(s string) bool {
	if len(s) != 4 || s[0] == '0' {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CheckCoverage tells which internet products reach a Swiss postcode.
func CheckCoverage(postalCode string) (api.Coverage, error) {
	plz := strings.TrimSpace(postalCode)
	if !validPostalCode(plz) {
		return api.Coverage{}, errf(api.ErrBadRequest, "postal_code must be a Swiss postcode, four digits from 1000 to 9999")
	}
	cov := api.Coverage{PostalCode: plz, City: cityOf[plz], Home5G: true}
	if cov.City == "" {
		for _, r := range regionOf {
			if strings.HasPrefix(plz, r.prefix) {
				cov.City = r.name
				break
			}
		}
	}
	tier := tierFiber1G
	switch {
	case hasPrefix(plz, ruralPrefixes):
		tier = tier5GOnly
	case hasPrefix(plz, urbanPrefixes):
		tier = tierFiber10G
	}
	switch tier {
	case tierFiber10G:
		cov.Fiber10G, cov.Fiber1G, cov.MaxDownMbit, cov.RecommendedProduct = true, true, 10000, ProductFiber10G
		cov.Note = "Fibre to the home with up to 10 Gbit/s is available at this address."
	case tierFiber1G:
		cov.Fiber1G, cov.MaxDownMbit, cov.RecommendedProduct = true, 1000, ProductFiber1G
		cov.Note = "Fibre with up to 1 Gbit/s is available; the 10 Gbit/s upgrade of this area is planned."
	default:
		cov.MaxDownMbit, cov.RecommendedProduct = 1000, Product5GHome
		cov.Note = "No fibre in this Alpine area yet; 5G Home delivers up to 1 Gbit/s over the mobile network."
	}
	return cov, nil
}

// covers reports whether an internet product can be delivered under a
// coverage answer. Products the model does not know are assumed available.
func covers(cov api.Coverage, productCode string) bool {
	switch productCode {
	case ProductFiber10G:
		return cov.Fiber10G
	case ProductFiber1G:
		return cov.Fiber1G
	case Product5GHome:
		return cov.Home5G
	}
	return true
}
