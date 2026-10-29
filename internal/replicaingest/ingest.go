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

func (r *Result) add(name string) {
	if name != "" {
		r.Skipped = append(r.Skipped, name)
	}
}

func (r Result) finish() Result {
	seen := map[string]bool{}
	out := r.Skipped[:0]
	for _, s := range r.Skipped {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	r.Skipped = out
	return r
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
	var o rawObj
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, fmt.Errorf("replicaingest: expected JSON object: %w", err)
	}
	if o == nil {
		return nil, fmt.Errorf("replicaingest: expected JSON object, got null")
	}
	return o, nil
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// optString returns the string value when the key is present, non-null and
// a JSON string. A wrong-typed value is counted as skipped.
func optString(o rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, ok := o[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &s, true
}

// optMoney parses reais into INTEGER cents with rounding half away from
// zero. A missing, null, negative or unparseable value yields NULL and is
// counted as skipped, never stored as 0.
func optMoney(o rawObj, res *Result, prefix, key string) (*int64, bool) {
	fp, ok := optNumber(o, res, prefix, key)
	if !ok {
		return nil, false
	}
	f := *fp
	if f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		res.add(prefix + key)
		return nil, false
	}
	cents := int64(math.Round(f * 100))
	if cents < 0 {
		res.add(prefix + key)
		return nil, false
	}
	return &cents, true
}

// optQty parses a REAL quantity. Missing, null or unparseable is NULL.
func optQty(o rawObj, res *Result, prefix, key string) (*float64, bool) {
	return optNumber(o, res, prefix, key)
}

func optNumber(o rawObj, res *Result, prefix, key string) (*float64, bool) {
	raw, ok := o[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return &f, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &f, true
}

// optInt parses an integer column. A non-integral number or unparseable
// value is counted as skipped and yields NULL.
func optInt(o rawObj, res *Result, prefix, key string) (*int64, bool) {
	raw, ok := o[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return &n, true
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		if f != math.Trunc(f) {
			res.add(prefix + key)
			return nil, false
		}
		n := int64(f)
		return &n, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		res.add(prefix + key)
		return nil, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	return &n, true
}

// optBool parses a 0/1 boolean column from a JSON boolean or number.
func optBool(o rawObj, res *Result, prefix, key string) (*int, bool) {
	raw, ok := o[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		if b {
			one := 1
			return &one, true
		}
		zero := 0
		return &zero, true
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		if f == 0 {
			zero := 0
			return &zero, true
		}
		if f == 1 {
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
func optTime(o rawObj, res *Result, prefix, key string) (*string, bool) {
	s, ok := optString(o, res, prefix, key)
	if !ok || *s == "" {
		return nil, false
	}
	got, err := replica.ParseTimestamp(*s)
	if err != nil {
		res.add(prefix + key)
		return nil, false
	}
	if got == "" {
		return nil, false
	}
	return &got, true
}

// optID parses a required or optional Olist integer id.
func optID(o rawObj, res *Result, prefix, key string) (*int64, bool) {
	return optInt(o, res, prefix, key)
}

func optObj(o rawObj, res *Result, prefix, key string) (rawObj, bool) {
	raw, ok := o[key]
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

func optArray(o rawObj, res *Result, prefix, key string) ([]json.RawMessage, bool) {
	raw, ok := o[key]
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
func unknownTop(o rawObj, known map[string]bool) []string {
	var out []string
	for k := range o {
		if !known[k] {
			out = append(out, k)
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
func origemToText(o rawObj, res *Result, prefix string) (*string, bool, error) {
	raw, ok := o["origem"]
	if !ok || isNull(raw) {
		return nil, false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		var n int64
		if err2 := json.Unmarshal(raw, &n); err2 != nil {
			res.add(prefix + "origem")
			return nil, false, nil
		}
		s = strconv.FormatInt(n, 10)
	}
	if s == "" {
		return nil, false, nil
	}
	if err := checkEnum(prefix+"origem", s, productOrigemSet); err != nil {
		return nil, false, err
	}
	return &s, true, nil
}
