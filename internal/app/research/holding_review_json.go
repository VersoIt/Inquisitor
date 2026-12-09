package research

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode"

	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func decodeHoldingReview(ctx context.Context, raw []byte) (HoldingWalkForwardResult, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := checkHoldingJSONValue(ctx, d, "", 0, new(holdingJSONBudget)); err != nil {
		return HoldingWalkForwardResult{}, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return HoldingWalkForwardResult{}, fmt.Errorf("trailing review JSON")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var report HoldingWalkForwardResult
	if err := d.Decode(&report); err != nil {
		return HoldingWalkForwardResult{}, err
	}
	if err := checkHoldingNumericValues(ctx, reflect.ValueOf(report)); err != nil {
		return HoldingWalkForwardResult{}, err
	}
	return report, nil
}

// Bound shape/scalars before typed decoding can allocate large arrays or parse
// enormous decimal coefficients. This stricter opt-in check does not alter export.
type holdingJSONBudget struct {
	ledgers holdingLedgerBudget
	candles int
}

func checkHoldingJSONValue(ctx context.Context, d *json.Decoder, field string, depth int, budget *holdingJSONBudget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 32 {
		return fmt.Errorf("review JSON nesting exceeds safety limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch v := token.(type) {
	case string:
		if len(v) > 4096 {
			return fmt.Errorf("review JSON string exceeds verification limit")
		}
	case json.Number:
		if len(v) > 1024 {
			return fmt.Errorf("review JSON number exceeds verification limit")
		}
	case json.Delim:
		switch v {
		case '{':
			seen := make(map[string]bool)
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || len(name) > 128 {
					return fmt.Errorf("invalid review JSON field")
				}
				folded := holdingJSONFold(name)
				if seen[folded] {
					return fmt.Errorf("duplicate or invalid review JSON field")
				}
				seen[folded] = true
				if len(seen) > 256 {
					return fmt.Errorf("review JSON object exceeds field limit")
				}
				if err := checkHoldingJSONValue(ctx, d, name, depth+1, budget); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case '[':
			limit := 100000
			switch holdingJSONFold(field) {
			case "WINDOWS":
				limit = domain.MaxHoldingWalkForwardWindows
			case "TRAINING", "HOLDINGS", "USAGE":
				limit = domain.MaxHoldingWalkForwardCandidates
			case "CHECKS":
				limit = 128
			case "GROUPS":
				limit = 32
			}
			for n := 0; d.More(); n++ {
				if n >= limit {
					return fmt.Errorf("review JSON array exceeds verification limit")
				}
				if strings.EqualFold(field, "TestTrades") || strings.EqualFold(field, "Rows") {
					if err := budget.ledgers.add(1); err != nil {
						return err
					}
				}
				if strings.EqualFold(field, "Candles") {
					budget.candles++
					if budget.candles > domain.MaxHoldingWalkForwardBars {
						return fmt.Errorf("total archived source candles exceed verification limit")
					}
				}
				if err := checkHoldingJSONValue(ctx, d, "", depth+1, budget); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		default:
			return fmt.Errorf("invalid review JSON delimiter")
		}
	}
	return nil
}

// Match encoding/json's case-insensitive field lookup, including Unicode fold
// aliases such as long-s. Distinct spellings must not overwrite one typed field.
func holdingJSONFold(name string) string {
	var key strings.Builder
	for _, r := range name {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
		key.WriteRune(r)
	}
	return key.String()
}

var holdingDecimalType = reflect.TypeOf(decimal.Decimal{})
var holdingMetricsType = reflect.TypeOf(domain.Metrics{})

func checkHoldingNumericValues(ctx context.Context, v reflect.Value) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if v.Type() == holdingDecimalType {
		n := v.Interface().(decimal.Decimal)
		if n.Exponent() < -128 || n.Exponent() > 128 || n.Coefficient().BitLen() > 2048 {
			return fmt.Errorf("review decimal bounds exceeded")
		}
		return nil
	}
	if v.Type() == holdingMetricsType {
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).Kind() != reflect.String || v.Type().Field(i).Name == "TemporalPartitionVersion" {
				continue
			}
			raw := v.Field(i).String()
			if raw == "" {
				continue
			}
			if len(raw) > 1024 || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "eE") {
				return fmt.Errorf("review metric requires bounded fixed-point text")
			}
			if _, err := decimal.NewFromString(raw); err != nil {
				return fmt.Errorf("invalid decimal review metric")
			}
		}
	}
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return checkHoldingNumericValues(ctx, v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				if err := checkHoldingNumericValues(ctx, v.Field(i)); err != nil {
					return err
				}
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			if err := checkHoldingNumericValues(ctx, v.Index(i)); err != nil {
				return err
			}
		}
	}
	return nil
}
