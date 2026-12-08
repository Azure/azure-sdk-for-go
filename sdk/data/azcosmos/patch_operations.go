// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

// cSpell:ignore azsdk

package azcosmos

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

type patchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	From  string          `json:"from,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

// PatchOperations is an ordered set of changes for [ContainerClient.PatchItem].
//
// PatchOperations is provisional. It may change or be removed before azcosmos/v2 reaches a stable
// release.
//
// Its zero value is ready to use. Values are encoded and copied when appended, so later changes
// to caller-owned maps, slices, or byte buffers do not change the patch. Copying PatchOperations
// also produces an independent builder: appending to either copy does not change the other.
//
// Patch execution uses the driver's automatic strategy by default; [PatchItemOptions.Strategy] can
// select an explicit strategy. Operations that are not intrinsically retry-safe can use a
// client-side read-modify-write path, which permanently adds the internal _azsdkPatchTracking
// property to the item. Reuse [PatchItemOptions.TrackingID] when retrying the same tracked patch
// across calls; duplicate suppression lasts only while the item's tracking entry is retained.
type PatchOperations struct {
	operations []patchOperation
	condition  string
	err        error
}

// SetCondition sets or replaces the SQL predicate for the patch, for example "from c where c.count = 0".
// A blank or invalid UTF-8 condition returns an error and prevents the patch from being sent.
//
// A condition requires server-side execution. Set [PatchItemOptions.Strategy] to [PatchStrategyServerSide]
// if automatic execution would choose client-side read-modify-write. A false predicate leaves the
// item unchanged and returns [CodePreconditionFailed] (HTTP 412, sub-status 1110).
func (p *PatchOperations) SetCondition(condition string) error {
	if err := p.checkError(); err != nil {
		return err
	}
	if strings.TrimSpace(condition) == "" {
		return p.setError(errors.New("azcosmos: patch condition must not be blank"))
	}
	if !utf8.ValidString(condition) {
		return p.setError(errors.New("azcosmos: patch condition must contain valid UTF-8"))
	}
	p.condition = condition
	return nil
}

// AppendAdd appends an operation that adds a value at path.
func (p *PatchOperations) AppendAdd(path string, value any) error {
	return p.appendValue("add", path, value, false)
}

// AppendSet appends an operation that sets a value at path, adding it when it does not exist.
func (p *PatchOperations) AppendSet(path string, value any) error {
	return p.appendValue("set", path, value, false)
}

// AppendReplace appends an operation that replaces the existing value at path.
func (p *PatchOperations) AppendReplace(path string, value any) error {
	return p.appendValue("replace", path, value, false)
}

// AppendRemove appends an operation that removes the value at path.
func (p *PatchOperations) AppendRemove(path string) error {
	if err := p.prepareAppend("remove", path); err != nil {
		return err
	}
	p.appendOwned(patchOperation{Op: "remove", Path: path})
	return nil
}

// AppendIncrement appends an operation that increments the number at path by value.
//
// value must encode as one JSON number. NaN, infinities, strings, objects, arrays, booleans, and
// null are rejected. Floating-point Go values retain their floating-point representation even when
// whole-valued.
func (p *PatchOperations) AppendIncrement(path string, value any) error {
	return p.appendValue("incr", path, value, true)
}

// AppendMove appends an operation that moves a value from fromPath to path.
func (p *PatchOperations) AppendMove(fromPath string, path string) error {
	if err := p.prepareAppend("move", path); err != nil {
		return err
	}
	if err := validatePatchPath(fromPath); err != nil {
		return p.setError(fmt.Errorf("azcosmos: patch move source path: %w", err))
	}
	p.appendOwned(patchOperation{Op: "move", Path: path, From: fromPath})
	return nil
}

func (p *PatchOperations) appendValue(op string, path string, value any, numberOnly bool) error {
	if err := p.prepareAppend(op, path); err != nil {
		return err
	}

	var encoded []byte
	var err error
	if numberOnly {
		encoded, err = marshalPatchIncrementValue(value)
	} else {
		encoded, err = json.Marshal(value)
	}
	if err != nil {
		return p.setError(fmt.Errorf("azcosmos: encoding patch %s value: %w", op, err))
	}
	if numberOnly && !isJSONNumber(encoded) {
		return p.setError(errors.New("azcosmos: patch increment value must be a JSON number"))
	}

	p.appendOwned(patchOperation{
		Op:    op,
		Path:  path,
		Value: append(json.RawMessage(nil), encoded...),
	})
	return nil
}

func (p *PatchOperations) checkError() error {
	if p == nil {
		return errors.New("azcosmos: PatchOperations must not be nil")
	}
	return p.err
}

func (p *PatchOperations) prepareAppend(op string, path string) error {
	if err := p.checkError(); err != nil {
		return err
	}
	if err := validatePatchPath(path); err != nil {
		return p.setError(fmt.Errorf("azcosmos: patch %s path: %w", op, err))
	}
	return nil
}

func (p *PatchOperations) appendOwned(operation patchOperation) {
	operations := make([]patchOperation, len(p.operations)+1)
	copy(operations, p.operations)
	operations[len(p.operations)] = operation
	p.operations = operations
}

func (p *PatchOperations) setError(err error) error {
	if p != nil && p.err == nil {
		p.err = err
	}
	return err
}

func (p PatchOperations) marshal() ([]byte, error) {
	if p.err != nil {
		return nil, p.err
	}
	if len(p.operations) == 0 {
		return nil, errors.New("azcosmos: patch must contain at least one operation")
	}
	return json.Marshal(struct {
		Operations []patchOperation `json:"operations"`
		Condition  string           `json:"condition,omitempty"`
	}{
		Operations: p.operations,
		Condition:  p.condition,
	})
}

func marshalPatchIncrementValue(value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	reflected := reflect.ValueOf(value)
	for reflected.IsValid() && (reflected.Kind() == reflect.Interface || reflected.Kind() == reflect.Pointer) {
		if reflected.IsNil() {
			break
		}
		reflected = reflected.Elem()
	}
	if reflected.IsValid() {
		switch reflected.Kind() {
		case reflect.Float32, reflect.Float64:
			if !bytes.ContainsAny(encoded, ".eE") {
				encoded = append(encoded, '.', '0')
			}
		}
	}
	return encoded, nil
}

func validatePatchPath(path string) error {
	if !utf8.ValidString(path) {
		return errors.New("path must contain valid UTF-8")
	}
	if path == "" || path[0] != '/' {
		return errors.New("path must be a non-empty RFC 6901 JSON pointer beginning with '/'")
	}
	for i := 0; i < len(path); i++ {
		if path[i] != '~' {
			continue
		}
		if i+1 >= len(path) || (path[i+1] != '0' && path[i+1] != '1') {
			return errors.New("path contains an invalid RFC 6901 escape; '~' must be followed by '0' or '1'")
		}
		i++
	}
	return nil
}

func isJSONNumber(encoded []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return false
	}
	if _, ok := value.(json.Number); !ok {
		return false
	}
	return decoder.Decode(&struct{}{}) == io.EOF
}
