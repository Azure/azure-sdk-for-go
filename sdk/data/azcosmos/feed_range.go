// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// FeedRange is an immutable effective-partition-key interval.
// Equal bounds denote a single EPK, not an empty interval, as defined by the native driver.
// Bounds compare as hexadecimal byte strings, ignoring case and trailing zero bytes.
// It owns no native resources and can be shared across workers. Its zero value is invalid.
type FeedRange struct {
	serialized   string
	minInclusive string
	maxExclusive string
}

// newFeedRange constructs an effective-partition-key interval from hexadecimal bounds.
// Empty minInclusive denotes the beginning of the key space; "FF" is its exclusive end.
func newFeedRange(minInclusive, maxExclusive string) (FeedRange, error) {
	if strings.ContainsAny(minInclusive+maxExclusive, "\x00") {
		return FeedRange{}, errors.New("azcosmos: feed range bounds must not contain a NUL byte")
	}
	if _, err := hex.DecodeString(minInclusive); err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid minimum feed range bound: %w", err)
	}
	if _, err := hex.DecodeString(maxExclusive); err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid maximum feed range bound: %w", err)
	}
	minInclusive, maxExclusive = strings.ToUpper(minInclusive), strings.ToUpper(maxExclusive)
	if compareEPK(minInclusive, maxExclusive) > 0 {
		return FeedRange{}, errors.New("azcosmos: feed range minimum exceeds maximum")
	}
	wire := feedRangeWire{Range: feedRangeWireBounds{Min: minInclusive, Max: maxExclusive, IsMinInclusive: true}}
	data, err := json.Marshal(wire)
	if err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: serializing feed range: %w", err)
	}
	return FeedRange{serialized: base64.StdEncoding.EncodeToString(data), minInclusive: minInclusive, maxExclusive: maxExclusive}, nil
}

// ParseFeedRange parses the native driver's stable, opaque string representation.
// Serialization preserves EPK bounds, not a logical partition key's identity.
func ParseFeedRange(serialized string) (FeedRange, error) {
	if serialized == "" || strings.ContainsAny(serialized, "\x00\r\n") {
		return FeedRange{}, errors.New("azcosmos: invalid serialized feed range")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(serialized)
	if err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid serialized feed range: %w", err)
	}
	if !utf8.Valid(data) {
		return FeedRange{}, errors.New("azcosmos: serialized feed range contains invalid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	root, err := decodeFeedRangeObject(decoder, map[string]bool{"Range": true})
	if err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid serialized feed range: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return FeedRange{}, errors.New("azcosmos: invalid trailing feed range data")
	}
	rangeJSON, ok := root["Range"]
	if !ok {
		return FeedRange{}, errors.New("azcosmos: serialized feed range is missing Range")
	}
	inner := json.NewDecoder(bytes.NewReader(rangeJSON))
	fields, err := decodeFeedRangeObject(inner, map[string]bool{"min": true, "max": true, "isMinInclusive": true, "isMaxInclusive": true})
	if err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid serialized feed range: %w", err)
	}
	var bounds struct {
		Min            *string `json:"min"`
		Max            *string `json:"max"`
		IsMinInclusive *bool   `json:"isMinInclusive"`
		IsMaxInclusive *bool   `json:"isMaxInclusive"`
	}
	canonical, err := json.Marshal(fields)
	if err != nil {
		return FeedRange{}, fmt.Errorf("azcosmos: invalid serialized feed range: %w", err)
	}
	if err := json.Unmarshal(canonical, &bounds); err != nil || bounds.Min == nil || bounds.Max == nil || bounds.IsMinInclusive == nil || bounds.IsMaxInclusive == nil || !*bounds.IsMinInclusive || *bounds.IsMaxInclusive {
		return FeedRange{}, errors.New("azcosmos: invalid serialized feed range bounds")
	}
	return newFeedRange(*bounds.Min, *bounds.Max)
}

type feedRangeWireBounds struct {
	Min            string `json:"min"`
	Max            string `json:"max"`
	IsMinInclusive bool   `json:"isMinInclusive"`
	IsMaxInclusive bool   `json:"isMaxInclusive"`
}

type feedRangeWire struct {
	Range feedRangeWireBounds `json:"Range"`
}

func decodeFeedRangeObject(decoder *json.Decoder, known map[string]bool) (map[string]json.RawMessage, error) {
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errors.New("expected object")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("expected field name")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if known[key] {
			if _, duplicate := fields[key]; duplicate {
				return nil, fmt.Errorf("duplicate field %q", key)
			}
			fields[key] = value
		}
	}
	_, err = decoder.Token()
	return fields, err
}

func compareEPK(a, b string) int {
	for strings.HasSuffix(a, "00") {
		a = a[:len(a)-2]
	}
	for strings.HasSuffix(b, "00") {
		b = b[:len(b)-2]
	}
	return strings.Compare(a, b)
}

// String returns the persistable native representation, or "" for the zero value.
// Persist it with the container identity and that range's checkpoint, not a physical range ID.
func (r FeedRange) String() string { return r.serialized }

// IsSubsetOf reports whether r is contained in other.
// A point is a subset of any range containing it; an interval is never a subset of a point.
// Invalid zero values return an error.
func (r FeedRange) IsSubsetOf(other FeedRange) (bool, error) {
	return r.compare(other, false)
}

// Overlaps reports whether the two intervals intersect.
// Adjacent half-open intervals do not overlap, and a point overlaps a range containing it.
// Invalid zero values return an error.
func (r FeedRange) Overlaps(other FeedRange) (bool, error) {
	return r.compare(other, true)
}

func (r FeedRange) compare(other FeedRange, overlaps bool) (bool, error) {
	if err := r.validate(); err != nil {
		return false, err
	}
	if err := other.validate(); err != nil {
		return false, err
	}
	point := compareEPK(r.minInclusive, r.maxExclusive) == 0
	otherPoint := compareEPK(other.minInclusive, other.maxExclusive) == 0
	contains := func(interval FeedRange, isPoint bool, key string) bool {
		if isPoint {
			return compareEPK(interval.minInclusive, key) == 0
		}
		return compareEPK(interval.minInclusive, key) <= 0 && compareEPK(key, interval.maxExclusive) < 0
	}
	if overlaps {
		if point {
			return contains(other, otherPoint, r.minInclusive), nil
		}
		if otherPoint {
			return contains(r, false, other.minInclusive), nil
		}
		return compareEPK(r.minInclusive, other.maxExclusive) < 0 && compareEPK(other.minInclusive, r.maxExclusive) < 0, nil
	}
	if point {
		return contains(other, otherPoint, r.minInclusive), nil
	}
	return !otherPoint && compareEPK(other.minInclusive, r.minInclusive) <= 0 && compareEPK(r.maxExclusive, other.maxExclusive) <= 0, nil
}

func (r FeedRange) validate() error {
	if r.serialized == "" {
		return errors.New("azcosmos: feed range must not be the zero value")
	}
	return nil
}

// GetFeedRangesOptions configures discovery. Nil selects native cached discovery.
type GetFeedRangesOptions struct {
	// ForceRefresh requests a native routing-map refresh. Go maintains no topology cache.
	// A failed refresh can return cached success: https://github.com/Azure/azure-sdk-for-rust/issues/5637.
	ForceRefresh bool
}

// GetFeedRangeForPartitionKeyOptions configures partition-key-to-feed-range conversion.
type GetFeedRangeForPartitionKeyOptions struct {
	// Placeholder for future optional parameters.
}

// GetFeedRangesResponse contains independently owned ranges in native order.
type GetFeedRangesResponse struct {
	Response
	FeedRanges []FeedRange
}

// FeedRangeResponse contains a constructed range.
type FeedRangeResponse struct {
	Response
	FeedRange FeedRange
}

// GetFeedRanges discovers the container's current effective-partition-key intervals.
// Ranges are logical scopes, not stable worker IDs; native cursors handle topology changes.
// Context cancellation bounds the Go wait; Client.Close drains admitted native work.
func (c *ContainerClient) GetFeedRanges(ctx context.Context, options *GetFeedRangesOptions) (out GetFeedRangesResponse, resultErr error) {
	if ctx == nil {
		return GetFeedRangesResponse{}, errors.New("azcosmos: context must not be nil")
	}
	release, err := c.database.client.acquire()
	if err != nil {
		return GetFeedRangesResponse{}, err
	}
	defer func() {
		release()
		c.database.client.reportDiagnostics(ctx, "GetFeedRanges", c.database.id, c.id, out.ActivityID, out.Diagnostics, resultErr)
	}()
	if err := ctx.Err(); err != nil {
		return GetFeedRangesResponse{}, err
	}
	forceRefresh := options != nil && options.ForceRefresh
	return c.getFeedRanges(ctx, forceRefresh)
}

// GetFeedRangeForPartitionKey constructs a range using the container's cached native key definition.
// Complete keys and hierarchical prefixes are normalized to persistable EPK bounds.
// Container resolution may contact the service on a cache miss. options may be nil.
// Use the original partition key when logical-key identity is required for reads.
func (c *ContainerClient) GetFeedRangeForPartitionKey(ctx context.Context, partitionKey PartitionKey, options *GetFeedRangeForPartitionKeyOptions) (out FeedRangeResponse, resultErr error) {
	if err := validateItemArguments(partitionKey); err != nil {
		return FeedRangeResponse{}, err
	}
	if ctx == nil {
		return FeedRangeResponse{}, errors.New("azcosmos: context must not be nil")
	}
	release, err := c.database.client.acquire()
	if err != nil {
		return FeedRangeResponse{}, err
	}
	defer func() {
		release()
		c.database.client.reportDiagnostics(ctx, "GetFeedRangeForPartitionKey", c.database.id, c.id, out.ActivityID, out.Diagnostics, resultErr)
	}()
	if err := ctx.Err(); err != nil {
		return FeedRangeResponse{}, err
	}
	return c.getFeedRangeForPartitionKey(ctx, partitionKey)
}
