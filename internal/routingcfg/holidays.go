package routingcfg

import (
	"fmt"
	"strings"
	"time"
)

// Supported Swiss cantons (all 26 cantons + "CH" national marker).
var validCantons = map[string]bool{
	"CH": true,
	"AG": true, "AI": true, "AR": true, "BE": true, "BL": true, "BS": true,
	"FR": true, "GE": true, "GL": true, "GR": true, "JU": true, "LU": true,
	"NE": true, "NW": true, "OW": true, "SG": true, "SH": true, "SO": true,
	"SZ": true, "TG": true, "TI": true, "UR": true, "VD": true, "VS": true,
	"ZG": true, "ZH": true,
}

// IsValidCanton reports whether code is a recognized two-letter Swiss canton code or "CH".
func IsValidCanton(code string) bool {
	return validCantons[strings.ToUpper(strings.TrimSpace(code))]
}

// SwissHolidays returns the statutory public holidays for the given year and
// Swiss canton code (e.g. "ZH", "BE", "GE", "BS", "TI", or "CH" for national only).
func SwissHolidays(year int, canton string) []Holiday {
	c := strings.ToUpper(strings.TrimSpace(canton))
	easter := easterSunday(year)
	date := func(month time.Month, day int) string {
		return fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	}
	offset := func(days int) string {
		return easter.AddDate(0, 0, days).Format("2006-01-02")
	}

	holidays := []Holiday{
		{Date: date(time.January, 1), Name: "Neujahr", Canton: "CH"},
		{Date: offset(39), Name: "Auffahrt (Ascension Day)", Canton: "CH"},
		{Date: date(time.August, 1), Name: "Bundesfeiertag", Canton: "CH"},
		{Date: date(time.December, 25), Name: "Weihnachtstag", Canton: "CH"},
	}

	switch c {
	case "ZH":
		holidays = append(holidays,
			Holiday{Date: date(time.January, 2), Name: "Berchtoldstag", Canton: "ZH"},
			Holiday{Date: offset(-2), Name: "Karfreitag", Canton: "ZH"},
			Holiday{Date: offset(1), Name: "Ostermontag", Canton: "ZH"},
			Holiday{Date: date(time.May, 1), Name: "Tag der Arbeit", Canton: "ZH"},
			Holiday{Date: offset(50), Name: "Pfingstmontag", Canton: "ZH"},
			Holiday{Date: date(time.December, 26), Name: "Stephanstag", Canton: "ZH"},
		)
	case "BE":
		holidays = append(holidays,
			Holiday{Date: date(time.January, 2), Name: "Berchtoldstag", Canton: "BE"},
			Holiday{Date: offset(-2), Name: "Karfreitag", Canton: "BE"},
			Holiday{Date: offset(1), Name: "Ostermontag", Canton: "BE"},
			Holiday{Date: offset(50), Name: "Pfingstmontag", Canton: "BE"},
			Holiday{Date: date(time.December, 26), Name: "Stephanstag", Canton: "BE"},
		)
	case "GE":
		jeuneGenevois := firstSundayOfSeptember(year).AddDate(0, 0, 4)
		holidays = append(holidays,
			Holiday{Date: offset(-2), Name: "Vendredi saint", Canton: "GE"},
			Holiday{Date: offset(1), Name: "Lundi de Pâques", Canton: "GE"},
			Holiday{Date: offset(50), Name: "Lundi de Pentecôte", Canton: "GE"},
			Holiday{Date: jeuneGenevois.Format("2006-01-02"), Name: "Jeûne genevois", Canton: "GE"},
			Holiday{Date: date(time.December, 31), Name: "Restauration de la République", Canton: "GE"},
		)
	case "BS":
		holidays = append(holidays,
			Holiday{Date: offset(-2), Name: "Karfreitag", Canton: "BS"},
			Holiday{Date: offset(1), Name: "Ostermontag", Canton: "BS"},
			Holiday{Date: date(time.May, 1), Name: "Tag der Arbeit", Canton: "BS"},
			Holiday{Date: offset(50), Name: "Pfingstmontag", Canton: "BS"},
			Holiday{Date: date(time.December, 26), Name: "Stephanstag", Canton: "BS"},
		)
	case "TI":
		holidays = append(holidays,
			Holiday{Date: date(time.January, 6), Name: "Epifania", Canton: "TI"},
			Holiday{Date: offset(1), Name: "Lunedì di Pasqua", Canton: "TI"},
			Holiday{Date: offset(60), Name: "Corpus Domini", Canton: "TI"},
			Holiday{Date: date(time.June, 29), Name: "Santi Pietro e Paolo", Canton: "TI"},
			Holiday{Date: date(time.August, 15), Name: "Assunzione", Canton: "TI"},
			Holiday{Date: date(time.November, 1), Name: "Ognissanti", Canton: "TI"},
			Holiday{Date: date(time.December, 8), Name: "Immacolata Concezione", Canton: "TI"},
			Holiday{Date: date(time.December, 26), Name: "Santo Stefano", Canton: "TI"},
		)
	case "VD":
		lundiDuJeune := thirdSundayOfSeptember(year).AddDate(0, 0, 1)
		holidays = append(holidays,
			Holiday{Date: date(time.January, 2), Name: "Saint-Berchtold", Canton: "VD"},
			Holiday{Date: offset(-2), Name: "Vendredi saint", Canton: "VD"},
			Holiday{Date: offset(1), Name: "Lundi de Pâques", Canton: "VD"},
			Holiday{Date: offset(50), Name: "Lundi de Pentecôte", Canton: "VD"},
			Holiday{Date: lundiDuJeune.Format("2006-01-02"), Name: "Lundi du Jeûne fédéral", Canton: "VD"},
		)
	case "CH", "":
		// National holidays already added.
	default:
		// Standard fallback for other Swiss cantons: include Good Friday, Easter Monday,
		// Whit Monday, and St. Stephen's Day which are observed across most cantons.
		holidays = append(holidays,
			Holiday{Date: offset(-2), Name: "Karfreitag", Canton: c},
			Holiday{Date: offset(1), Name: "Ostermontag", Canton: c},
			Holiday{Date: offset(50), Name: "Pfingstmontag", Canton: c},
			Holiday{Date: date(time.December, 26), Name: "Stephanstag", Canton: c},
		)
	}
	return holidays
}

// CheckSwissHoliday checks whether the given timestamp falls on a statutory
// holiday for any of the specified cantons (or national CH holidays when cantons is empty).
func CheckSwissHoliday(at time.Time, cantons []string) (Holiday, bool) {
	dateStr := at.Format("2006-01-02")
	year := at.Year()
	if len(cantons) == 0 {
		for _, h := range SwissHolidays(year, "CH") {
			if h.Date == dateStr {
				return h, true
			}
		}
		return Holiday{}, false
	}
	for _, canton := range cantons {
		for _, h := range SwissHolidays(year, canton) {
			if h.Date == dateStr {
				return h, true
			}
		}
	}
	return Holiday{}, false
}

// easterSunday computes Gregorian Easter Sunday using the Meeus/Jones/Butcher algorithm.
func easterSunday(year int) time.Time {
	a := year % 19
	b := year / 100
	c := year % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := ((h + l - 7*m + 114) % 31) + 1
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func firstSundayOfSeptember(year int) time.Time {
	t := time.Date(year, time.September, 1, 0, 0, 0, 0, time.UTC)
	offset := (int(time.Sunday) - int(t.Weekday()) + 7) % 7
	return t.AddDate(0, 0, offset)
}

func thirdSundayOfSeptember(year int) time.Time {
	return firstSundayOfSeptember(year).AddDate(0, 0, 14)
}
