package designmemory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

const maxCanonicalDepth = 64

// CanonicalJSON encodes a normalized design-memory value deterministically:
// UTF-8, no extra whitespace, struct/map keys in deterministic order, and no
// floating-point numbers. Physical quantities must already be integer values in
// their canonical base units (for example um, mV, mA, raw). Maps must have
// string keys. Arrays keep their order because order is semantic only where
// the schema says so; callers sorting sets before calling this function.
func CanonicalJSON(v any) ([]byte, error) {
	if err := rejectFloats(reflect.ValueOf(v), 0); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("canonical JSON: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SemanticHash returns the full lowercase SHA-256 of CanonicalJSON(v).
func SemanticHash(v any) (string, error) {
	b, err := CanonicalJSON(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ContentID returns "dm_" plus the first 16 lowercase hex characters of the
// semantic hash. Callers pass the semantic envelope only: volatile provenance,
// derived status and attestation metadata are excluded by the record builder.
func ContentID(v any) (string, error) {
	h, err := SemanticHash(v)
	if err != nil {
		return "", err
	}
	return "dm_" + h[:16], nil
}

func rejectFloats(v reflect.Value, depth int) error {
	if depth > maxCanonicalDepth {
		return fmt.Errorf("canonical JSON: nesting exceeds %d", maxCanonicalDepth)
	}
	if !v.IsValid() {
		return nil
	}
	if v.Type() == reflect.TypeOf(json.Number("")) {
		if _, err := strconv.ParseInt(v.String(), 10, 64); err != nil {
			return fmt.Errorf("canonical JSON: non-integer json.Number %q is forbidden", v.String())
		}
		return nil
	}
	switch v.Kind() {
	case reflect.Float32, reflect.Float64:
		return fmt.Errorf("canonical JSON: floating-point value at %s is forbidden; use integer base units", v.Type())
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return rejectFloats(v.Elem(), depth+1)
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 && v.Type() == reflect.TypeOf(json.RawMessage(nil)) {
			// RawMessage is expected to be pre-normalized JSON; reject obvious
			// non-integer numbers by scanning the raw token.
			return rejectRawFraction(v.Bytes())
		}
		for i := 0; i < v.Len(); i++ {
			if err := rejectFloats(v.Index(i), depth+1); err != nil {
				return err
			}
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("canonical JSON: map key type %s is not string", v.Type().Key())
		}
		iter := v.MapRange()
		for iter.Next() {
			if err := rejectFloats(iter.Value(), depth+1); err != nil {
				return err
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if !v.Type().Field(i).IsExported() {
				continue
			}
			if err := rejectFloats(v.Field(i), depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectRawFraction(b []byte) error {
	// The only caller here is json.RawMessage. Decode with UseNumber and walk
	// the generic value so 3.14 or 1e3 cannot slip through.
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("canonical JSON: invalid raw JSON: %w", err)
	}
	return rejectGenericNumbers(v)
}

func rejectGenericNumbers(v any) error {
	switch x := v.(type) {
	case float64, float32:
		return fmt.Errorf("canonical JSON: floating-point value is forbidden; use integer base units")
	case json.Number:
		if _, err := strconv.ParseInt(string(x), 10, 64); err != nil {
			return fmt.Errorf("canonical JSON: non-integer number %q is forbidden", x)
		}
	case []any:
		for _, e := range x {
			if err := rejectGenericNumbers(e); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, e := range x {
			if err := rejectGenericNumbers(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsLowerHex64 reports whether s is a 64-character lowercase hex SHA-256.
func IsLowerHex64(s string) bool { return isLowerHex(s, 64) }

// ValidRecordID reports whether s has the frozen dm_<16 lowercase hex> shape.
func ValidRecordID(s string) bool {
	return strings.HasPrefix(s, "dm_") && isLowerHex(s[3:], 16)
}
