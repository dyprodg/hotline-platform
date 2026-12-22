package telco

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func TestPriceBundles(t *testing.T) {
	for _, tc := range []struct {
		name            string
		codes           []string
		bundle          string
		monthly, oneOff int64
	}{
		{"mobile only", []string{ProductMobilePlus5G}, "", 4900, 0},
		{"duo internet and mobile", []string{ProductFiber1G, ProductMobilePlus5G}, "Kombi Duo", 5900 + 4900 - 1500, 0},
		{"duo internet and tv", []string{ProductFiber1G, ProductTVBasic}, "Kombi Duo", 5900 + 1500 - 1500, 0},
		{"trio with free mesh pod", []string{ProductFiber10G, ProductTVPlus4K, ProductMobilePlus5G, HWMeshPod}, "Kombi Trio", 7900 + 2900 + 4900 - 2500, 0},
		{"mesh pod without trio costs", []string{ProductFiber1G, HWMeshPod}, "", 5900, 12900},
		{"included router is free", []string{ProductFiber10G, HWFiberBoxPro}, "", 7900, 0},
		{"quattro", []string{ProductFiber1G, ProductTVBasic, ProductMobileStart, ProductLandline}, "Kombi Quattro", 5900 + 1500 + 2900 + 1000 - 3000, 0},
		// Family Advantage: the cheaper SIM costs 20 % less.
		{"family", []string{ProductMobileEurope5G, ProductMobileStart}, "", 6900 + 2900 - 580, 0},
		{"trio and family", []string{ProductFiber1G, ProductTVBasic, ProductMobilePlus5G, ProductMobilePlus5G}, "Kombi Trio", 5900 + 1500 + 4900*2 - 2500 - 980, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Price(tc.codes)
			if err != nil {
				t.Fatal(err)
			}
			name := ""
			if p.Bundle != nil {
				name = p.Bundle.Name
			}
			if p.MonthlyRappen != tc.monthly || p.OneOffRappen != tc.oneOff || name != tc.bundle {
				t.Fatalf("got %d/%d %q, want %d/%d %q: %+v", p.MonthlyRappen, p.OneOffRappen, name, tc.monthly, tc.oneOff, tc.bundle, p.Lines)
			}
			var sum int64
			for _, l := range p.Lines {
				sum += l.MonthlyRappen
			}
			if sum != p.MonthlyRappen {
				t.Errorf("lines sum to %d, total %d", sum, p.MonthlyRappen)
			}
			again, _ := Price(tc.codes)
			a, _ := json.Marshal(p)
			b, _ := json.Marshal(again)
			if string(a) != string(b) {
				t.Error("pricing is not deterministic")
			}
		})
	}
	if _, err := Price([]string{"nope"}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("unknown product: %v", err)
	}
}

func TestQuoteCodes(t *testing.T) {
	got, err := QuoteCodes([]string{ProductFiber1G, ProductMobileStart}, "kombi_trio", nil)
	if err != nil || !slices.Contains(got, ProductTVBasic) {
		t.Fatalf("trio fills tv: %v %v", got, err)
	}
	got, err = QuoteCodes([]string{ProductFiber1G}, "Kombi Quattro", []string{ProductFiber10G, ProductLandline, ProductTVReplay})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ProductFiber10G, ProductLandline, ProductTVReplay}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s missing in %v", w, got)
		}
	}
	if slices.Contains(got, ProductFiber1G) {
		t.Errorf("fiber 1G not replaced: %v", got)
	}
	if _, err := QuoteCodes(nil, "", []string{ProductTVCinemaSports}); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("tv add-on without tv: %v", err)
	}
	if _, err := QuoteCodes(nil, "kombi_ultra", nil); CodeOf(err) != api.ErrBadRequest {
		t.Errorf("unknown bundle: %v", err)
	}
}

func TestCatalogNamesAndCodes(t *testing.T) {
	code := regexp.MustCompile(`^[a-z0-9_]+$`)
	seen := map[string]bool{}
	for _, p := range Products() {
		if !code.MatchString(p.Code) || seen[p.Code] || p.Name == "" || p.Description == "" {
			t.Errorf("product %+v", p)
		}
		seen[p.Code] = true
		if p.Includes != "" {
			if hw, ok := ProductByCode(p.Includes); !ok || hw.Kind != KindHardware {
				t.Errorf("%s includes %s", p.Code, p.Includes)
			}
		}
		if p.Kind != KindHardware && p.ContractKind == "" {
			t.Errorf("%s has no contract kind", p.Code)
		}
	}
	for _, want := range []string{"Mobile Start", "Mobile Plus 5G", "Mobile Europe 5G", "Mobile World Pro", "Fiber 1G", "Fiber 10G",
		"5G Home", "TV Basic", "TV Plus 4K", "TV Cinema & Sports", "Extra TV-Box", "FiberBox Pro Wi-Fi 7", "FiberBox 6",
		"5G HomeBox", "TV-Box 4K HDR", "Wi-Fi 7 Mesh Pod"} {
		if !slices.ContainsFunc(Products(), func(p Product) bool { return p.Name == want }) {
			t.Errorf("catalog lacks %s", want)
		}
	}
	if b, ok := BundleByCode("Kombi Trio"); !ok || b.FreeHardware != HWMeshPod || !strings.HasPrefix(b.Name, "Kombi") {
		t.Errorf("Kombi Trio: %+v", b)
	}
}
