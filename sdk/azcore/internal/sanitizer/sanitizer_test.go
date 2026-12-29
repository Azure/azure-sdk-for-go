// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package sanitizer

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetSanitizedHeader(t *testing.T) {
	s := New(Options{AllowedHeaders: []string{"allowed"}})
	header := http.Header{
		"allowed":      []string{"first", "second"},
		"Content-Type": []string{"application/json"},
		"secret":       []string{"hidden"},
	}
	require.Equal(t, "first", s.GetSanitizedHeader("allowed", header))
	require.Equal(t, "application/json", s.GetSanitizedHeader("content-type", header))
	require.Equal(t, redactedValue, s.GetSanitizedHeader("secret", header))
	require.Empty(t, s.GetSanitizedHeader("allowed", nil))
}

func TestGetSanitizedURLString(t *testing.T) {
	s := New(Options{})
	u, err := url.Parse("https://example.com/item?api-version=1&name=value")
	require.NoError(t, err)
	const sanitized = "https://example.com/item?api-version=1&name=REDACTED"
	for _, tc := range []struct {
		name   string
		prefix string
		suffix string
	}{
		{name: "ASCII", prefix: "Denied: ", suffix: " (403)"},
		{name: "shorter when lowercased", prefix: "\u0130stek: "},
		{name: "longer when lowercased", prefix: strings.Repeat("\xb0", 50), suffix: "\xb0"},
		{name: "non-ASCII after URL", prefix: "GET ", suffix: " \u0130\xb0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.prefix+sanitized+tc.suffix, s.GetSanitizedURLString(tc.prefix+u.String()+tc.suffix, u))
		})
	}

	t.Run("case insensitive", func(t *testing.T) {
		require.Equal(t, "failed: "+sanitized, s.GetSanitizedURLString("failed: HTTPS://EXAMPLE.COM/item?api-version=1&name=value", u))
	})
	t.Run("URL not in string", func(t *testing.T) {
		const str = "\u0130\xb0 failed"
		require.Equal(t, str, s.GetSanitizedURLString(str, u))
	})
	t.Run("no query", func(t *testing.T) {
		noQuery, err := url.Parse("https://example.com/item")
		require.NoError(t, err)
		require.Equal(t, "failed: "+noQuery.String(), s.GetSanitizedURLString("failed: "+noQuery.String(), noQuery))
	})
}
