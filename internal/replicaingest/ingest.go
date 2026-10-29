package replicaingest

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/replica"
)

// Result reports one write. Skipped holds the sorted, de-duplicated names
// of JSON fields that were seen but not stored: unknown or undocumented
// fields, derived values with no column, and values that were missing or
// unparseable where the column stays NULL.
type Result struct {
	Skipped []string
}

func (result *Result) add(name string) {
	if name != "" {
		result.Skipped = append(result.Skipped, name)
	}
}

func (result Result) finish() Result {
	seen := map[string]bool{}
	out := result.Skipped[:0]
	for _, field := range result.Skipped {
		if !seen[field] {
			seen[field] = true
			out = append(out, field)
		}
	}
	sort.Strings(out)
	result.Skipped = out
	return result
}

// Stub describes a foreign-key target row that does not exist yet. Texts
// holds the text columns the child carries for it (for example a name);
// they fill a stub row and never overwrite a real row.
type Stub struct {
	Table string
	ID    int64
	Texts map[string]string
}

// rawObj is one decoded JSON object.
type rawObj map[string]json.RawMessage

func asObject(raw json.RawMessage) (rawObj, error) {
	var object rawObj
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("replicaingest: expected JSON object: %w", err)
	}
	if object == nil {
		return nil, fmt.Errorf("replicaingest: expected JSON object, got null")
	}
	return object, nil
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// optString returns the string value when the key is present, non-null and
// a JSON string. A wrong-typed value is counted as skipped.
func optString(object rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &text, true
}

// optMoney parses reais into INTEGER cents with rounding half away from
// zero. A missing, null, negative or unparseable value yields NULL and is
// counted as skipped, never stored as 0.
func optMoney(object rawObj, res *Result, prefix, key string) (*int64, bool) {
	parsed, ok := optNumber(object, res, prefix, key)
	if !ok {
		return nil, false
	}
	amount := *parsed
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		res.add(prefix + key)
		return nil, false
	}
	cents := int64(math.Round(amount * 100))
	if cents < 0 {
		res.add(prefix + key)
		return nil, false
	}
	return &cents, true
}

// optQty parses a REAL quantity. Missing, null or unparseable is NULL.
func optQty(object rawObj, res *Result, prefix, key string) (*float64, bool) {
	return optNumber(object, res, prefix, key)
}

func optNumber(object rawObj, res *Result, prefix, key string) (*float64, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return &number, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, false
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &number, true
}

// optInt parses an integer column. A non-integral number or unparseable
// value is counted as skipped and yields NULL.
func optInt(object rawObj, res *Result, prefix, key string) (*int64, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var parsed int64
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return &parsed, true
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		if number != math.Trunc(number) {
			res.add(prefix + key)
			return nil, false
		}
		truncated := int64(number)
		return &truncated, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, false
	}
	parsed, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &parsed, true
}

// optBool parses a 0/1 boolean column from a JSON boolean or number.
func optBool(object rawObj, res *Result, prefix, key string) (*int, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var flag bool
	if err := json.Unmarshal(raw, &flag); err == nil {
		if flag {
			one := 1
			return &one, true
		}
		zero := 0
		return &zero, true
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		if number == 0 {
			zero := 0
			return &zero, true
		}
		if number == 1 {
			one := 1
			return &one, true
		}
		res.add(prefix + key)
		return nil, false
	}
	res.add(prefix + key)
	return nil, false
}

// optTime parses one Olist timestamp through replica.ParseTimestamp and
// returns the RFC 3339 text in America/Sao_Paulo (or DATE) for storage. Empty stays NULL;
// unparseable is counted as skipped and stays NULL.
func optTime(object rawObj, res *Result, prefix, key string) (*string, bool) {
	text, ok := optString(object, res, prefix, key)
	if !ok || *text == "" {
		return nil, false
	}
	parsed, err := replica.ParseTimestamp(*text)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	if parsed == "" {
		return nil, false
	}
	return &parsed, true
}

// optID parses a required or optional Olist integer id.
func optID(object rawObj, res *Result, prefix, key string) (*int64, bool) {
	return optInt(object, res, prefix, key)
}

func optObj(object rawObj, res *Result, prefix, key string) (rawObj, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	sub, err := asObject(raw)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return sub, true
}

func optArray(object rawObj, res *Result, prefix, key string) ([]json.RawMessage, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return arr, true
}

// checkEnum rejects a carried string value outside the schema CHECK list.
func checkEnum(field, val string, allowed map[string]bool) error {
	if !allowed[val] {
		return fmt.Errorf("replicaingest: field %q value %q outside enum", field, val)
	}
	return nil
}

// checkIntEnum rejects a carried integer value outside the CHECK list.
func checkIntEnum(field string, val int64, allowed map[int64]bool) error {
	if !allowed[val] {
		return fmt.Errorf("replicaingest: field %q value %d outside enum", field, val)
	}
	return nil
}

// unknownTop returns the sorted keys of o that are not in known.
func unknownTop(object rawObj, known map[string]bool) []string {
	var out []string
	for key := range object {
		if !known[key] {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

var (
	productTipoSet         = map[string]bool{"K": true, "S": true, "V": true, "F": true, "M": true}
	productTipoVariacaoSet = map[string]bool{"N": true, "P": true, "V": true}
	productSituacaoSet     = map[string]bool{"A": true, "I": true, "E": true}
	productOrigemSet       = map[string]bool{"0": true, "4": true, "5": true, "3": true, "8": true, "1": true, "6": true, "2": true, "7": true}
	embalagemTipoSet       = map[int64]bool{0: true, 1: true, 2: true, 3: true}

	contactTipoPessoaSet = map[string]bool{"J": true, "F": true, "E": true, "X": true}
	contactSituacaoSet   = map[string]bool{"B": true, "A": true, "I": true, "E": true}
	contactStatusCrmSet  = map[string]bool{"L": true, "P": true, "C": true, "I": true}
	estadoCivilSet       = map[int64]bool{1: true, 2: true, 3: true, 4: true, 5: true}
	sexoSet              = map[string]bool{"masculino": true, "feminino": true}
	regimeTributarioSet  = map[int64]bool{1: true, 2: true, 3: true, 4: true}
)

// origemToText normalizes the origem code to TEXT. The swagger enum is
// integer codes while the replica column holds the same codes as TEXT, so
// both JSON numbers and strings are accepted.
func origemToText(object rawObj, res *Result, prefix string) (*string, bool, error) {
	raw, ok := object["origem"]
	if !ok || isNull(raw) {
		return nil, false, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		var code int64
		if numberErr := json.Unmarshal(raw, &code); numberErr != nil {
			res.add(prefix + "origem")
			return nil, false, nil
		}
		text = strconv.FormatInt(code, 10)
	}
	if text == "" {
		return nil, false, nil
	}
	if err := checkEnum(prefix+"origem", text, productOrigemSet); err != nil {
		return nil, false, err
	}
	return &text, true, nil
}
