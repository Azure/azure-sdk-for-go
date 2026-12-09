// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeedRangeInvalidValues(t *testing.T) {
	for _, serialized := range []string{"", "a\x00b"} {
		value, err := ParseFeedRange(serialized)
		require.Zero(t, value)
		require.Error(t, err)
	}
	for _, bounds := range [][2]string{{"\x00", "FF"}, {"", "F\x00F"}} {
		value, err := newFeedRange(bounds[0], bounds[1])
		require.Zero(t, value)
		require.ErrorContains(t, err, "NUL")
	}
	var zero FeedRange
	ok, err := zero.IsSubsetOf(zero)
	require.False(t, ok)
	require.ErrorContains(t, err, "zero value")
	ok, err = zero.Overlaps(zero)
	require.False(t, ok)
	require.ErrorContains(t, err, "zero value")

}

func TestFeedRangeWireAndBounds(t *testing.T) {
	for _, tt := range []struct {
		min, max, wantMin, wantMax, encoded string
	}{
		{"", "FF", "", "FF", "eyJSYW5nZSI6eyJtaW4iOiIiLCJtYXgiOiJGRiIsImlzTWluSW5jbHVzaXZlIjp0cnVlLCJpc01heEluY2x1c2l2ZSI6ZmFsc2V9fQ=="},
		{"3a0000", "3a00ff", "3A0000", "3A00FF", "eyJSYW5nZSI6eyJtaW4iOiIzQTAwMDAiLCJtYXgiOiIzQTAwRkYiLCJpc01pbkluY2x1c2l2ZSI6dHJ1ZSwiaXNNYXhJbmNsdXNpdmUiOmZhbHNlfX0="},
	} {
		r, err := newFeedRange(tt.min, tt.max)
		require.NoError(t, err)
		require.Equal(t, tt.wantMin, r.minInclusive)
		require.Equal(t, tt.wantMax, r.maxExclusive)
		require.Equal(t, tt.encoded, r.String())
		parsed, err := ParseFeedRange(tt.encoded)
		require.NoError(t, err)
		require.Equal(t, r, parsed)
	}
	point, err := newFeedRange("", "")
	require.NoError(t, err)
	require.NotEmpty(t, point.String(), "empty bounds still form a valid point")
	lowercase := base64.StdEncoding.EncodeToString([]byte(`{"Range":{"min":"3a0000","max":"3a00ff","isMinInclusive":true,"isMaxInclusive":false}}`))
	parsed, err := ParseFeedRange(lowercase)
	require.NoError(t, err)
	require.Equal(t, "3A0000", parsed.minInclusive)
	require.Equal(t, "3A00FF", parsed.maxExclusive)
	require.Equal(t, "eyJSYW5nZSI6eyJtaW4iOiIzQTAwMDAiLCJtYXgiOiIzQTAwRkYiLCJpc01pbkluY2x1c2l2ZSI6dHJ1ZSwiaXNNYXhJbmNsdXNpdmUiOmZhbHNlfX0=", parsed.String())
	for _, bounds := range [][2]string{{"F", "FF"}, {"GG", "FF"}, {"FF", "80"}, {"", "é"}, {"00", "0"}} {
		value, err := newFeedRange(bounds[0], bounds[1])
		require.Zero(t, value)
		require.Error(t, err, "%q", bounds)
	}
}

func TestFeedRangeParseMalformed(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"range":{"min":"","max":"FF","isMinInclusive":true,"isMaxInclusive":false}}`,
		`{"Range":{"min":"","max":"FF","isMinInclusive":true}}`,
		`{"Range":{"min":"","max":"FF","isMinInclusive":true,"isMaxInclusive":null}}`,
		`{"Range":{"min":"","max":"FF","isMinInclusive":true,"isMaxInclusive":true}}`,
		`{"Range":{"min":"","min":"80","max":"FF","isMinInclusive":true,"isMaxInclusive":false}}`,
		`{"Range":{"min":"FF","max":"","isMinInclusive":true,"isMaxInclusive":false}}`,
		`{"Range":{"min":"","max":"FF","isMinInclusive":true,"isMaxInclusive":false}}{}`,
	} {
		value, err := ParseFeedRange(base64.StdEncoding.EncodeToString([]byte(raw)))
		require.Zero(t, value)
		require.Error(t, err, "%s", raw)
	}
	value, err := ParseFeedRange("eyJ9\n")
	require.Zero(t, value)
	require.Error(t, err)
}

func TestFeedRangeRelations(t *testing.T) {
	for _, tt := range []struct {
		aMin, aMax, bMin, bMax string
		subset, overlap        bool
	}{
		{"", "80", "80", "FF", false, false},
		{"", "80", "", "FF", true, true},
		{"80", "8000", "", "80", false, false},
		{"80", "8000", "80", "FF", true, true},
		{"8000", "80", "800000", "80", true, true},
		{"00", "0000", "", "", true, true},
		{"80", "FF", "80", "80", false, true},
		{"", "80", "80", "80", false, false},
	} {
		left, err := newFeedRange(tt.aMin, tt.aMax)
		require.NoError(t, err)
		right, err := newFeedRange(tt.bMin, tt.bMax)
		require.NoError(t, err)
		subset, err := left.IsSubsetOf(right)
		require.NoError(t, err)
		require.Equal(t, tt.subset, subset, "%+v", tt)
		overlap, err := left.Overlaps(right)
		require.NoError(t, err)
		require.Equal(t, tt.overlap, overlap, "%+v", tt)
	}
}

func TestFeedRangeDiscoveryLifetimeOrdering(t *testing.T) {
	container := newTestContainer(t)
	page, err := container.GetFeedRanges(nil, nil) //nolint:staticcheck // verifies the boundary guard
	require.Zero(t, page)
	require.ErrorContains(t, err, "context must not be nil")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	page, err = container.GetFeedRanges(ctx, nil)
	require.Zero(t, page)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, container.database.client.Close())
	page, err = container.GetFeedRanges(ctx, nil)
	require.Zero(t, page)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientClosed, cosmosErr.Code)

	response, err := container.GetFeedRangeForPartitionKey(ctx, PartitionKey{}, nil)
	require.Zero(t, response)
	require.ErrorContains(t, err, "partition key")
	response, err = container.GetFeedRangeForPartitionKey(ctx, NewPartitionKeyString("synthetic"), nil)
	require.Zero(t, response)
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientClosed, cosmosErr.Code)
}
