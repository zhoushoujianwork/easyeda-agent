package designmemory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// FactKind is the type of one controlled target fact.
type FactKind string

const (
	FactBool     FactKind = "boolean"
	FactInt      FactKind = "integer"
	FactQuantity FactKind = "quantity"
	FactEnum     FactKind = "enum"
)

// Canonical integer base units used by P0 facts.
const (
	UnitUm   = "um"   // PCB length; mm = 1000 um
	UnitMdeg = "mdeg" // angle; deg = 1000 mdeg
	UnitMV   = "mV"   // voltage; V = 1000 mV
	UnitMA   = "mA"   // current; A = 1000 mA
	UnitRaw  = "raw"  // schematic coordinate (0.01 inch)
)

// FactField is one entry in the controlled target-facts vocabulary.
type FactField struct {
	Path        string   `json:"path"`
	Kind        FactKind `json:"kind"`
	Unit        string   `json:"unit,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Min         *int64   `json:"min,omitempty"`
	Max         *int64   `json:"max,omitempty"`
	Description string   `json:"description"`
}

var factFields = []FactField{
	{Path: "target.board.bgaPresent", Kind: FactBool, Description: "目标板是否含 BGA 器件"},
	{Path: "target.board.copperLayers", Kind: FactInt, Min: int64Ptr(1), Max: int64Ptr(64), Description: "铜层数"},
	{Path: "target.board.outline.mode", Kind: FactEnum, Enum: []string{"fixed", "adjustable"}, Description: "板框是固定尺寸还是可调整"},
	{Path: "target.board.sizeMm.height", Kind: FactQuantity, Unit: UnitUm, Min: int64Ptr(1000), Max: int64Ptr(2000000), Description: "目标板高（规范单位 um；支持 mm）"},
	{Path: "target.board.sizeMm.width", Kind: FactQuantity, Unit: UnitUm, Min: int64Ptr(1000), Max: int64Ptr(2000000), Description: "目标板宽（规范单位 um；支持 mm）"},
	{Path: "target.board.thicknessMm", Kind: FactQuantity, Unit: UnitUm, Min: int64Ptr(100), Max: int64Ptr(20000), Description: "板厚（规范单位 um；支持 mm）"},
	{Path: "target.interfaces.can", Kind: FactBool, Description: "是否要求 CAN 接口"},
	{Path: "target.interfaces.ethernet", Kind: FactBool, Description: "是否要求以太网接口"},
	{Path: "target.interfaces.usb", Kind: FactBool, Description: "是否要求 USB 接口"},
	{Path: "target.manufacturing.handSolder", Kind: FactBool, Description: "是否手焊优先"},
	{Path: "target.manufacturing.jlcBasicOnly", Kind: FactBool, Description: "是否限制仅 JLC Basic 器件"},
	{Path: "target.parts.hasBga", Kind: FactBool, Description: "是否使用 BGA 封装"},
	{Path: "target.requirements.controlledImpedance", Kind: FactBool, Description: "是否需要受控阻抗"},
	{Path: "target.requirements.lowNoiseLdo", Kind: FactBool, Description: "是否需要低噪声 LDO"},
	{Path: "target.supply.3v3", Kind: FactBool, Description: "是否需要 3.3V 电源轨"},
	{Path: "target.supply.3v3.currentMaxMa", Kind: FactQuantity, Unit: UnitMA, Min: int64Ptr(0), Max: int64Ptr(100000), Description: "3.3V 需求电流（规范单位 mA；支持 A）"},
	{Path: "target.supply.5v0", Kind: FactBool, Description: "是否需要 5V 电源轨"},
	{Path: "target.supply.5v0.currentMaxMa", Kind: FactQuantity, Unit: UnitMA, Min: int64Ptr(0), Max: int64Ptr(100000), Description: "5V 需求电流（规范单位 mA；支持 A）"},
	{Path: "target.supply.vin.maxVoltage", Kind: FactQuantity, Unit: UnitMV, Min: int64Ptr(0), Max: int64Ptr(100000), Description: "输入最高电压（规范单位 mV；支持 V）"},
}

var factByPath = func() map[string]FactField {
	out := make(map[string]FactField, len(factFields))
	for _, f := range factFields {
		out[f.Path] = f
	}
	return out
}()

// unitFactors maps canonical base unit -> accepted input unit -> multiplier to
// canonical units. Values are exact rationals; all conversions reject results
// that are not whole base units.
var unitFactors = map[string]map[string]*big.Rat{
	UnitUm: {
		"um": big.NewRat(1, 1),
		"mm": big.NewRat(1000, 1),
	},
	UnitMdeg: {
		"mdeg": big.NewRat(1, 1),
		"deg":  big.NewRat(1000, 1),
	},
	UnitMV: {
		"mV": big.NewRat(1, 1),
		"V":  big.NewRat(1000, 1),
	},
	UnitMA: {
		"mA": big.NewRat(1, 1),
		"A":  big.NewRat(1000, 1),
	},
	UnitRaw: {
		"raw": big.NewRat(1, 1),
	},
}

func int64Ptr(v int64) *int64 { return &v }

// FactVocabulary returns a copy of the controlled P0 facts list, sorted by path.
func FactVocabulary() []FactField {
	out := make([]FactField, 0, len(factFields))
	for _, f := range factFields {
		c := f
		if f.Enum != nil {
			c.Enum = append([]string(nil), f.Enum...)
		}
		if f.Min != nil {
			v := *f.Min
			c.Min = &v
		}
		if f.Max != nil {
			v := *f.Max
			c.Max = &v
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// LookupFactField finds a canonical "target.*" field in the controlled vocabulary.
func LookupFactField(path string) (FactField, bool) {
	f, ok := factByPath[path]
	return f, ok
}

// FactValue is a validated value in canonical integer/base-unit form.
type FactValue struct {
	Path string   `json:"path"`
	Kind FactKind `json:"kind"`
	Bool bool     `json:"bool,omitempty"`
	Int  int64    `json:"int,omitempty"`
	Unit string   `json:"unit,omitempty"`
	Enum string   `json:"enum,omitempty"`
}

// Facts is a validated target-facts document.
type Facts struct {
	SchemaVersion int
	values        map[string]FactValue
}

// EmptyFacts returns a valid facts document with no supplied fields. Every
// predicate then evaluates to unknown until facts are provided.
func EmptyFacts() *Facts {
	return &Facts{SchemaVersion: SchemaVersion, values: map[string]FactValue{}}
}

// Get returns a supplied fact; absent fields are reported as (zero, false) and
// predicate evaluation maps that to unknown, never to false/true.
func (f *Facts) Get(path string) (FactValue, bool) {
	if f == nil {
		return FactValue{}, false
	}
	v, ok := f.values[path]
	return v, ok
}

// Paths returns supplied fact paths in sorted order.
func (f *Facts) Paths() []string {
	if f == nil {
		return nil
	}
	out := make([]string, 0, len(f.values))
	for p := range f.values {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// ParseFactsJSON parses {"schemaVersion":1,"facts":{...}}. Unknown top-level or
// facts fields, wrong types, unsupported units, non-integral canonical values
// and out-of-range values are errors.
func ParseFactsJSON(raw []byte) (*Facts, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	var doc struct {
		SchemaVersion int                        `json:"schemaVersion"`
		Facts         map[string]json.RawMessage `json:"facts"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("facts JSON: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("facts JSON: %w", err)
	}
	if doc.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("facts JSON: unsupported schemaVersion %d (want %d)", doc.SchemaVersion, SchemaVersion)
	}
	if doc.Facts == nil {
		return nil, fmt.Errorf("facts JSON: facts object is required")
	}
	f := &Facts{SchemaVersion: doc.SchemaVersion, values: make(map[string]FactValue, len(doc.Facts))}
	paths := make([]string, 0, len(doc.Facts))
	for p := range doc.Facts {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		field, ok := LookupFactField(p)
		if !ok {
			return nil, fmt.Errorf("facts JSON: unknown fact field %q", p)
		}
		v, err := ParseFactValue(field, doc.Facts[p])
		if err != nil {
			return nil, fmt.Errorf("facts JSON: %s: %w", p, err)
		}
		f.values[p] = v
	}
	return f, nil
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

// ParseFactValue validates one fact value against its vocabulary field and
// converts quantities to the canonical integer base unit.
func ParseFactValue(field FactField, raw json.RawMessage) (FactValue, error) {
	if _, ok := LookupFactField(field.Path); !ok {
		return FactValue{}, fmt.Errorf("unknown fact field %q", field.Path)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return FactValue{}, fmt.Errorf("invalid value: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return FactValue{}, err
	}
	out := FactValue{Path: field.Path, Kind: field.Kind}
	switch field.Kind {
	case FactBool:
		b, ok := v.(bool)
		if !ok {
			return FactValue{}, fmt.Errorf("expected boolean, got %T", v)
		}
		out.Bool = b
	case FactInt:
		n, ok := v.(json.Number)
		if !ok {
			return FactValue{}, fmt.Errorf("expected integer, got %T", v)
		}
		i, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil {
			return FactValue{}, fmt.Errorf("expected integer, got %q", n)
		}
		if err := checkIntRange(field, i); err != nil {
			return FactValue{}, err
		}
		out.Int = i
	case FactEnum:
		s, ok := v.(string)
		if !ok {
			return FactValue{}, fmt.Errorf("expected enum string, got %T", v)
		}
		found := false
		for _, e := range field.Enum {
			if s == e {
				found = true
				break
			}
		}
		if !found {
			return FactValue{}, fmt.Errorf("value %q not in enum %v", s, field.Enum)
		}
		out.Enum = s
	case FactQuantity:
		q, err := parseQuantityValue(v, field, true)
		if err != nil {
			return FactValue{}, err
		}
		out.Int = q
		out.Unit = field.Unit
	default:
		return FactValue{}, fmt.Errorf("unknown fact kind %q", field.Kind)
	}
	return out, nil
}

func checkIntRange(field FactField, i int64) error {
	if field.Min != nil && i < *field.Min {
		return fmt.Errorf("value %d below minimum %d", i, *field.Min)
	}
	if field.Max != nil && i > *field.Max {
		return fmt.Errorf("value %d above maximum %d", i, *field.Max)
	}
	return nil
}

// parseQuantityValue accepts {"value": <number|decimal string>, "unit": "<unit>"}.
func parseQuantityValue(v any, field FactField, enforceRange bool) (int64, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("expected quantity object {value, unit}, got %T", v)
	}
	for k := range m {
		if k != "value" && k != "unit" {
			return 0, fmt.Errorf("quantity object has unknown key %q", k)
		}
	}
	rawVal, ok := m["value"]
	if !ok {
		return 0, fmt.Errorf("quantity object is missing value")
	}
	unit, ok := m["unit"].(string)
	if !ok || unit == "" {
		return 0, fmt.Errorf("quantity object requires a string unit")
	}
	conv, ok := unitFactors[field.Unit][unit]
	if !ok {
		return 0, fmt.Errorf("unsupported unit %q for canonical unit %q", unit, field.Unit)
	}
	var numText string
	switch x := rawVal.(type) {
	case json.Number:
		numText = string(x)
	case string:
		numText = x
	default:
		return 0, fmt.Errorf("quantity value must be a number or decimal string")
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(numText))
	if !ok {
		return 0, fmt.Errorf("invalid decimal %q", numText)
	}
	r.Mul(r, conv)
	if !r.IsInt() {
		return 0, fmt.Errorf("value %s %s is not a whole number of canonical %s units", numText, unit, field.Unit)
	}
	n := r.Num()
	if !n.IsInt64() {
		return 0, fmt.Errorf("value %s %s overflows canonical %s", numText, unit, field.Unit)
	}
	i := n.Int64()
	if enforceRange {
		if err := checkIntRange(field, i); err != nil {
			return 0, err
		}
	}
	return i, nil
}

// ParseQuantity converts a typed quantity object to the canonical integer base
// unit declared by field. It is shared by facts and predicate rhs parsing.
func ParseQuantity(field FactField, raw json.RawMessage) (int64, error) {
	if field.Kind != FactQuantity {
		return 0, fmt.Errorf("field %s is not a quantity", field.Path)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, fmt.Errorf("invalid quantity: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return 0, err
	}
	return parseQuantityValue(v, field, false)
}

// QuantityInputUnits returns the accepted input units for a canonical unit,
// sorted; it is used for schema output and tests.
func QuantityInputUnits(canonical string) []string {
	units := unitFactors[canonical]
	out := make([]string, 0, len(units))
	for u := range units {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}
