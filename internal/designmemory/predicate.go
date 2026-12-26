package designmemory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Closed predicate grammar limits.
const (
	maxPredicateDepth = 32
	maxPredicateNodes = 256
)

// Predicate is the JSON wire form of a closed declarative reuse predicate.
// Required defaults to true when omitted. Composite kinds:
//   - allOf / anyOf use predicates (non-empty)
//   - not uses predicate
//
// Leaf kinds: eq, ne, lte, gte, in, range, exists.
//
// eq/ne/in/lte/gte use rhs. For a quantity fact rhs must be
// {"value": <number|decimal string>, "unit": "<unit>"}; range uses min/max in
// the same typed form. No arithmetic, scripts, functions or free expressions
// are accepted.
type Predicate struct {
	ID         string          `json:"id,omitempty"`
	Kind       string          `json:"kind"`
	LHS        string          `json:"lhs,omitempty"`
	RHS        json.RawMessage `json:"rhs,omitempty"`
	Min        json.RawMessage `json:"min,omitempty"`
	Max        json.RawMessage `json:"max,omitempty"`
	Predicates []Predicate     `json:"predicates,omitempty"`
	Predicate  *Predicate      `json:"predicate,omitempty"`
	Required   *bool           `json:"required,omitempty"`
}

type predicateOp int

const (
	opEQ predicateOp = iota + 1
	opNE
	opLTE
	opGTE
	opIn
	opRange
	opExists
	opAllOf
	opAnyOf
	opNot
)

// CompiledPredicate is a validated predicate with typed literals already
// converted to canonical integer/base units. Its internals are intentionally
// opaque to callers.
type CompiledPredicate struct {
	id       string
	required bool
	op       predicateOp
	field    FactField
	rhs      []FactValue // eq/ne/lte/gte use one; in uses one or more
	min      *FactValue
	max      *FactValue
	children []*CompiledPredicate
	child    *CompiledPredicate
}

// ID returns the optional predicate identifier.
func (p *CompiledPredicate) ID() string { return p.id }

// Required reports whether this top-level predicate can block reuse.
func (p *CompiledPredicate) Required() bool { return p.required }

var predicateOps = map[string]predicateOp{
	"eq": opEQ, "ne": opNE, "lte": opLTE, "gte": opGTE, "in": opIn,
	"range": opRange, "exists": opExists,
	"allOf": opAllOf, "anyOf": opAnyOf, "not": opNot,
}

// PredicateKinds returns the closed grammar in stable order.
func PredicateKinds() []string {
	return []string{"eq", "ne", "lte", "gte", "in", "range", "exists", "allOf", "anyOf", "not"}
}

// PredicateMaxDepth returns the frozen nesting limit.
func PredicateMaxDepth() int { return maxPredicateDepth }

// PredicateMaxNodes returns the frozen tree node limit.
func PredicateMaxNodes() int { return maxPredicateNodes }

// ParsePredicates decodes and compiles a JSON array of predicates using strict
// unknown-field rejection.
func ParsePredicates(raw []byte) ([]*CompiledPredicate, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	var wire []Predicate
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("predicates JSON: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("predicates JSON: %w", err)
	}
	out := make([]*CompiledPredicate, 0, len(wire))
	for i := range wire {
		c := &compileCounter{}
		cp, err := compilePredicate(wire[i], 1, c)
		if err != nil {
			id := wire[i].ID
			if id == "" {
				id = fmt.Sprintf("#%d", i)
			}
			return nil, fmt.Errorf("predicate %s: %w", id, err)
		}
		out = append(out, cp)
	}
	return out, nil
}

// CompilePredicate validates one predicate and converts its literals.
func CompilePredicate(p Predicate) (*CompiledPredicate, error) {
	return compilePredicate(p, 1, &compileCounter{})
}

type compileCounter struct{ nodes int }

func compilePredicate(p Predicate, depth int, c *compileCounter) (*CompiledPredicate, error) {
	if depth > maxPredicateDepth {
		return nil, fmt.Errorf("predicate nesting exceeds %d", maxPredicateDepth)
	}
	c.nodes++
	if c.nodes > maxPredicateNodes {
		return nil, fmt.Errorf("predicate tree exceeds %d nodes", maxPredicateNodes)
	}
	op, ok := predicateOps[p.Kind]
	if !ok {
		return nil, fmt.Errorf("unknown predicate kind %q", p.Kind)
	}
	out := &CompiledPredicate{id: p.ID, required: p.Required == nil || *p.Required, op: op}
	switch op {
	case opAllOf, opAnyOf:
		if p.LHS != "" || hasRaw(p.RHS) || hasRaw(p.Min) || hasRaw(p.Max) || p.Predicate != nil {
			return nil, fmt.Errorf("%s accepts only predicates", p.Kind)
		}
		if len(p.Predicates) == 0 {
			return nil, fmt.Errorf("%s requires at least one child predicate", p.Kind)
		}
		for i := range p.Predicates {
			child, err := compilePredicate(p.Predicates[i], depth+1, c)
			if err != nil {
				return nil, fmt.Errorf("child %d: %w", i, err)
			}
			out.children = append(out.children, child)
		}
		return out, nil
	case opNot:
		if p.LHS != "" || hasRaw(p.RHS) || hasRaw(p.Min) || hasRaw(p.Max) || len(p.Predicates) != 0 {
			return nil, fmt.Errorf("not accepts only one child predicate")
		}
		if p.Predicate == nil {
			return nil, fmt.Errorf("not requires a child predicate")
		}
		child, err := compilePredicate(*p.Predicate, depth+1, c)
		if err != nil {
			return nil, fmt.Errorf("child: %w", err)
		}
		out.child = child
		return out, nil
	}
	if len(p.Predicates) != 0 || p.Predicate != nil {
		return nil, fmt.Errorf("%s is a leaf predicate and cannot carry child predicates", p.Kind)
	}
	field, ok := LookupFactField(p.LHS)
	if !ok {
		return nil, fmt.Errorf("lhs %q is not in the controlled target facts vocabulary", p.LHS)
	}
	out.field = field
	if op == opExists {
		if hasRaw(p.RHS) || hasRaw(p.Min) || hasRaw(p.Max) {
			return nil, fmt.Errorf("exists accepts only lhs")
		}
		return out, nil
	}
	if op == opRange {
		if hasRaw(p.RHS) {
			return nil, fmt.Errorf("range uses min/max, not rhs")
		}
		if !hasRaw(p.Min) && !hasRaw(p.Max) {
			return nil, fmt.Errorf("range requires min and/or max")
		}
		if !comparableOrdered(field.Kind) {
			return nil, fmt.Errorf("range supports only integer or quantity facts, got %s", field.Kind)
		}
		if hasRaw(p.Min) {
			v, err := compileLiteral(field, p.Min)
			if err != nil {
				return nil, fmt.Errorf("min: %w", err)
			}
			out.min = &v
		}
		if hasRaw(p.Max) {
			v, err := compileLiteral(field, p.Max)
			if err != nil {
				return nil, fmt.Errorf("max: %w", err)
			}
			out.max = &v
		}
		if out.min != nil && out.max != nil && out.min.Int > out.max.Int {
			return nil, fmt.Errorf("range min %d is greater than max %d", out.min.Int, out.max.Int)
		}
		return out, nil
	}
	if hasRaw(p.Min) || hasRaw(p.Max) {
		return nil, fmt.Errorf("%s uses rhs, not min/max", p.Kind)
	}
	if !hasRaw(p.RHS) {
		return nil, fmt.Errorf("%s requires rhs", p.Kind)
	}
	if (op == opLTE || op == opGTE) && !comparableOrdered(field.Kind) {
		return nil, fmt.Errorf("%s supports only integer or quantity facts, got %s", p.Kind, field.Kind)
	}
	if op == opIn {
		var items []json.RawMessage
		dec := json.NewDecoder(bytes.NewReader(p.RHS))
		dec.UseNumber()
		if err := dec.Decode(&items); err != nil {
			return nil, fmt.Errorf("in rhs must be a JSON array: %w", err)
		}
		if err := ensureEOF(dec); err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("in rhs array must not be empty")
		}
		if field.Kind == FactQuantity || field.Kind == FactInt || field.Kind == FactBool || field.Kind == FactEnum {
			for i, item := range items {
				v, err := compileLiteral(field, item)
				if err != nil {
					return nil, fmt.Errorf("rhs[%d]: %w", i, err)
				}
				out.rhs = append(out.rhs, v)
			}
			return out, nil
		}
	}
	v, err := compileLiteral(field, p.RHS)
	if err != nil {
		return nil, fmt.Errorf("rhs: %w", err)
	}
	out.rhs = []FactValue{v}
	return out, nil
}

func hasRaw(r json.RawMessage) bool {
	return len(r) > 0 && string(bytes.TrimSpace(r)) != "null"
}

func comparableOrdered(k FactKind) bool {
	return k == FactInt || k == FactQuantity
}

func compileLiteral(field FactField, raw json.RawMessage) (FactValue, error) {
	if !hasRaw(raw) {
		return FactValue{}, fmt.Errorf("literal is missing or null")
	}
	out := FactValue{Path: field.Path, Kind: field.Kind}
	switch field.Kind {
	case FactBool:
		var b bool
		if err := decodeStrict(raw, &b); err != nil {
			return FactValue{}, fmt.Errorf("expected boolean: %w", err)
		}
		out.Bool = b
	case FactInt:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return FactValue{}, fmt.Errorf("invalid integer: %w", err)
		}
		if err := ensureEOF(dec); err != nil {
			return FactValue{}, err
		}
		n, ok := v.(json.Number)
		if !ok {
			return FactValue{}, fmt.Errorf("expected integer literal")
		}
		i, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil {
			return FactValue{}, fmt.Errorf("expected integer literal, got %q", n)
		}
		out.Int = i
	case FactEnum:
		var s string
		if err := decodeStrict(raw, &s); err != nil {
			return FactValue{}, fmt.Errorf("expected enum string: %w", err)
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
		i, err := ParseQuantity(field, raw)
		if err != nil {
			return FactValue{}, err
		}
		out.Int = i
		out.Unit = field.Unit
	default:
		return FactValue{}, fmt.Errorf("unknown fact kind %q", field.Kind)
	}
	return out, nil
}

func decodeStrict(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return ensureEOF(dec)
}

// Truth is the three-valued result of predicate evaluation. Unknown is never
// treated as true or false.
type Truth string

const (
	TruthTrue    Truth = "true"
	TruthFalse   Truth = "false"
	TruthUnknown Truth = "unknown"
)

// PredicateResult is one top-level predicate's evaluation.
type PredicateResult struct {
	ID       string `json:"id,omitempty"`
	Required bool   `json:"required"`
	Truth    Truth  `json:"truth"`
	Reason   string `json:"reason,omitempty"`
}

// PredicateReport holds top-level results and the aggregate of required
// predicates. RequiredTruth is true when there are no required predicates.
type PredicateReport struct {
	Results         []PredicateResult `json:"results"`
	RequiredTruth   Truth             `json:"requiredTruth"`
	FailedRequired  []string          `json:"failedRequired,omitempty"`
	UnknownRequired []string          `json:"unknownRequired,omitempty"`
}

// EvaluatePredicates evaluates all top-level predicates against facts. Missing
// facts produce unknown; optional (required:false) predicates are reported but
// never affect RequiredTruth.
func EvaluatePredicates(preds []*CompiledPredicate, facts *Facts) PredicateReport {
	rep := PredicateReport{RequiredTruth: TruthTrue}
	for i, p := range preds {
		truth, reason := evalPredicate(p, facts)
		id := p.id
		if id == "" {
			id = fmt.Sprintf("#%d", i)
		}
		rep.Results = append(rep.Results, PredicateResult{
			ID: p.id, Required: p.required, Truth: truth, Reason: reason,
		})
		if !p.required {
			continue
		}
		switch truth {
		case TruthFalse:
			rep.FailedRequired = append(rep.FailedRequired, id)
		case TruthUnknown:
			rep.UnknownRequired = append(rep.UnknownRequired, id)
		}
	}
	if len(rep.FailedRequired) > 0 {
		rep.RequiredTruth = TruthFalse
	} else if len(rep.UnknownRequired) > 0 {
		rep.RequiredTruth = TruthUnknown
	}
	return rep
}

func evalPredicate(p *CompiledPredicate, facts *Facts) (Truth, string) {
	switch p.op {
	case opAllOf:
		var unknownReason string
		for i, c := range p.children {
			t, r := evalPredicate(c, facts)
			switch t {
			case TruthFalse:
				return TruthFalse, fmt.Sprintf("allOf child %d is false: %s", i, r)
			case TruthUnknown:
				if unknownReason == "" {
					unknownReason = fmt.Sprintf("allOf child %d is unknown: %s", i, r)
				}
			}
		}
		if unknownReason != "" {
			return TruthUnknown, unknownReason
		}
		return TruthTrue, ""
	case opAnyOf:
		var unknownReason string
		for i, c := range p.children {
			t, r := evalPredicate(c, facts)
			switch t {
			case TruthTrue:
				return TruthTrue, ""
			case TruthUnknown:
				if unknownReason == "" {
					unknownReason = fmt.Sprintf("anyOf child %d is unknown: %s", i, r)
				}
			}
		}
		if unknownReason != "" {
			return TruthUnknown, unknownReason
		}
		return TruthFalse, ""
	case opNot:
		t, r := evalPredicate(p.child, facts)
		switch t {
		case TruthTrue:
			return TruthFalse, "not child is true"
		case TruthFalse:
			return TruthTrue, ""
		default:
			return TruthUnknown, "not child is unknown: " + r
		}
	}
	fv, ok := facts.Get(p.field.Path)
	if !ok {
		return TruthUnknown, "missing-fact:" + p.field.Path
	}
	if fv.Kind != p.field.Kind {
		return TruthUnknown, "kind-mismatch:" + p.field.Path
	}
	switch p.op {
	case opExists:
		return TruthTrue, ""
	case opEQ:
		return boolTruth(equalFact(fv, p.rhs[0])), ""
	case opNE:
		return boolTruth(!equalFact(fv, p.rhs[0])), ""
	case opLTE:
		return boolTruth(fv.Int <= p.rhs[0].Int), ""
	case opGTE:
		return boolTruth(fv.Int >= p.rhs[0].Int), ""
	case opIn:
		for _, lit := range p.rhs {
			if equalFact(fv, lit) {
				return TruthTrue, ""
			}
		}
		return TruthFalse, ""
	case opRange:
		if p.min != nil && fv.Int < p.min.Int {
			return TruthFalse, "below-min"
		}
		if p.max != nil && fv.Int > p.max.Int {
			return TruthFalse, "above-max"
		}
		return TruthTrue, ""
	}
	return TruthUnknown, "unsupported-op"
}

func boolTruth(b bool) Truth {
	if b {
		return TruthTrue
	}
	return TruthFalse
}

func equalFact(a, b FactValue) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case FactBool:
		return a.Bool == b.Bool
	case FactInt, FactQuantity:
		return a.Int == b.Int
	case FactEnum:
		return a.Enum == b.Enum
	}
	return false
}
