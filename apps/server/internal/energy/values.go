package energy

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/text/unicode/norm"
)

// This file holds the module's small value-level helpers: duplicated from
// products/values.go and customers/customers.go where noted, because
// depguard forbids internal/energy/** from importing either.

// utf16Length duplicates products/values.go's same-named helper: .NET
// string.Length counts UTF-16 code units, not runes, so a length check
// against a DTO's declared max length must too.
func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// gsrnValid is Gsrn.IsValid (DM/MeteringPoints/Gsrn.cs:20-21): exactly 18
// ASCII digits — no GS1 check-digit validation despite the type's doc
// comment (energy inventory §2.1a).
func gsrnValid(value string) bool {
	if len(value) != 18 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

// isNullOrValidGsrn is MeteringPointRequestExtensions.IsNullOrValidGsrn
// (MeteringPointRequest.cs:104): despite the name, a nil Gsrn does *not*
// pass — it behaves as "is present and valid" (energy inventory §2.1).
func isNullOrValidGsrn(value *string) bool {
	return value != nil && gsrnValid(*value)
}

// priceAreaValid is PriceArea.IsValid (DM/MeteringPoints/PriceArea.cs:5-9):
// two uppercase ASCII letters followed by one or two ASCII digits.
func priceAreaValid(value string) bool {
	if len(value) < 3 || len(value) > 4 {
		return false
	}
	if value[0] < 'A' || value[0] > 'Z' || value[1] < 'A' || value[1] > 'Z' {
		return false
	}
	for i := 2; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

// connectionStatuses are MeteringPoint's ConnectionStatus enum members, in
// their canonical (PascalCase) wire form.
var connectionStatuses = []string{"New", "Connected", "Disconnected"}

// parseConnectionStatus is the DTOs' `Enum.TryParse<ConnectionStatus>(value, true, out _)`
// check plus the domain's own default (MeteringPointRequest.cs:36,
// ToDomain:50): nil means "New", matching is case-insensitive, but the
// canonical member name is always what gets stored, regardless of the
// input's own casing.
func parseConnectionStatus(value *string) (string, bool) {
	if value == nil {
		return "New", true
	}
	for _, s := range connectionStatuses {
		if strings.EqualFold(s, *value) {
			return s, true
		}
	}
	return "", false
}

// isAllLetters is char.IsLetter applied to every rune (Unicode letter
// categories, not just ASCII) — the DTO's own country-code shape check
// (MeteringPointRequest.cs:28).
func isAllLetters(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// likeReplacer/likePattern duplicate customers/customers.go's ILIKE
// escaping (EscapeLikePattern, GetMeteringPointsEndpoint.cs:35): depguard
// forbids this module importing customers, and the function is three
// lines.
var likeReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func likePattern(search string) string {
	return "%" + likeReplacer.Replace(search) + "%"
}

// numericFromFloatPtr/floatPtrFromNumeric duplicate products/values.go's
// pgtype.Numeric<->float64 conversions (depguard forbids importing
// products): a nil pointer is SQL NULL both ways, and a non-nil value is
// formatted with its shortest round-tripping decimal text rather than
// rounded in Go — Postgres's numeric(14,3) column scale is where rounding
// happens (energy inventory §3.1 oddity 7), exactly as .NET relied on
// Postgres to do it.
// An infinity is refused here, as in products' own copy: pgtype scans one
// without error, though encoding/json refuses to decode one, so no request
// reaches it today. Scan's own error is returned rather than discarded, which
// would store a silent SQL NULL for a number the caller actually sent.
func numericFromFloatPtr(v *float64) (pgtype.Numeric, error) {
	if v == nil {
		return pgtype.Numeric{}, nil
	}
	if math.IsInf(*v, 0) {
		return pgtype.Numeric{}, fmt.Errorf("energy: %v is not a storable decimal", *v)
	}
	var n pgtype.Numeric
	if err := n.Scan(strconv.FormatFloat(*v, 'f', -1, 64)); err != nil {
		return pgtype.Numeric{}, fmt.Errorf("energy: %v is not a storable decimal: %w", *v, err)
	}
	return n, nil
}

func floatPtrFromNumeric(n pgtype.Numeric) *float64 {
	if !n.Valid {
		return nil
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	return &f.Float64
}

// roundKwh is v as a numeric(14,3) column stores it: rounded to three
// decimals, half away from zero, as Postgres rounds numeric — done on v's
// shortest decimal text, the very text numericFromFloatPtr sends, so the
// result is what the column would hold, not what float arithmetic would make
// of it. A value read back from the column is already rounded and comes back
// unchanged; a NaN or an infinity comes back as it is.
func roundKwh(v float64) float64 {
	return roundDecimals(v, 3)
}

// roundDecimals is roundKwh for any column scale: v rounded to places
// decimals, half away from zero, on its shortest decimal text. The spot
// prices' numeric(12,6) columns round to six (spot_prices_write.go).
func roundDecimals(v float64, places int) float64 {
	whole, frac, _ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'f', -1, 64), ".")
	if len(frac) <= places {
		return v
	}
	n, ok := new(big.Int).SetString(whole+frac[:places], 10)
	if !ok {
		return v
	}
	if frac[places] >= '5' {
		n.Add(n, big.NewInt(1))
	}
	r, err := strconv.ParseFloat(n.String()+"e-"+strconv.Itoa(places), 64)
	if err != nil {
		return v
	}
	return math.Copysign(r, v)
}

// numericFromFloat is numericFromFloatPtr's non-nullable counterpart, for a
// required numeric(14,3) field (ManualConsumptionRequest.QuantityKwh):
// formatted the same way — shortest round-tripping decimal text, with
// rounding left to Postgres's column scale.
func numericFromFloat(v float64) (pgtype.Numeric, error) {
	return numericFromFloatPtr(&v)
}

// floatFromNumeric is floatPtrFromNumeric's non-nullable counterpart, for a
// required numeric(14,3) response field. A NULL/invalid value — never
// produced by this module's own writes — reads back as zero.
func floatFromNumeric(n pgtype.Numeric) float64 {
	if v := floatPtrFromNumeric(n); v != nil {
		return *v
	}
	return 0
}

// consumptionQualities are a consumption interval's quality values, in their
// canonical form: Measured and Estimated as a meter or Elhub reports them,
// Corrected, and Manual for a reading added by hand. The aggregates flag a
// bucket holding Estimated or Corrected (queries/consumption.sql).
var consumptionQualities = []string{"Measured", "Estimated", "Corrected", "Manual"}

// consumptionQualityWords are the words a consumption file may use for a
// quality (energy import design D8): each canonical value and its Norwegian
// names, matched in lower case. Stipulert is how Norwegian grid companies say
// estimated.
var consumptionQualityWords = map[string]string{
	"målt": "Measured", "estimert": "Estimated", "stipulert": "Estimated", "korrigert": "Corrected", "manuell": "Manual",
}

// parseConsumptionQuality is a quality cell as stored: Measured when blank,
// else the canonical value it names, any case; ok is false for a word that
// names none.
func parseConsumptionQuality(cell string) (string, bool) {
	word := strings.ToLower(norm.NFC.String(strings.TrimSpace(cell)))
	if word == "" {
		return "Measured", true
	}
	for _, q := range consumptionQualities {
		if strings.ToLower(q) == word {
			return q, true
		}
	}
	q, ok := consumptionQualityWords[word]
	return q, ok
}
