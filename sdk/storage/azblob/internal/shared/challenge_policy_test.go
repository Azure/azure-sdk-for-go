// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package shared

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/stretchr/testify/require"
)

type credentialFunc func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (cf credentialFunc) GetToken(ctx context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return cf(ctx, options)
}

// captureTransport records the headers of the request it receives and answers 206.
type captureTransport struct {
	req *http.Request
}

func (c *captureTransport) Do(req *http.Request) (*http.Response, error) {
	c.req = req
	return &http.Response{
		Request:    req,
		StatusCode: http.StatusPartialContent,
		Status:     http.StatusText(http.StatusPartialContent),
		Header:     http.Header{},
		Body:       http.NoBody,
	}, nil
}

// The range policy moves Range to x-ms-range. With no Range header left, http.Transport would
// add Accept-Encoding: gzip and transparently gunzip the stored byte slice of a ranged response,
// so a ranged request pins identity unless the caller set an encoding.
func TestRangePolicyAcceptEncoding(t *testing.T) {
	for _, tt := range []struct {
		name           string
		rangeHeader    string
		acceptEncoding string
		wantXmsRange   string
		wantEncoding   string
	}{
		{"RangePinsIdentity", "bytes=0-9", "", "bytes=0-9", "identity"},
		{"CallerEncodingWins", "bytes=0-9", "br", "bytes=0-9", "br"},
		{"NoRangeUntouched", "", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := &captureTransport{}
			pl := runtime.NewPipeline("test", "v0.0.0",
				runtime.PipelineOptions{PerCall: []policy.Policy{NewRangePolicy()}},
				&policy.ClientOptions{Transport: rt, Retry: policy.RetryOptions{MaxRetries: -1}},
			)
			req, err := runtime.NewRequest(context.Background(), http.MethodGet, "https://localhost")
			require.NoError(t, err)
			if tt.rangeHeader != "" {
				req.Raw().Header["Range"] = []string{tt.rangeHeader}
			}
			if tt.acceptEncoding != "" {
				req.Raw().Header["Accept-Encoding"] = []string{tt.acceptEncoding}
			}

			_, err = pl.Do(req)
			require.NoError(t, err)

			require.Empty(t, rt.req.Header.Get("Range"))
			require.Equal(t, tt.wantXmsRange, HeaderValue(rt.req.Header, "x-ms-range"))
			require.Equal(t, tt.wantEncoding, rt.req.Header.Get("Accept-Encoding"))
		})
	}
}

func TestChallengePolicyStorage(t *testing.T) {
	accessToken := "***"
	storageScope := "https://storage.azure.com/.default"

	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithStatusCode(200),
	)
	authenticated := false
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		authenticated = true
		require.Equal(t, []string{storageScope}, tro.Scopes)
		return azcore.AccessToken{Token: accessToken, ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewStorageChallengePolicy(cred, storageScope, false)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)
	req, err := runtime.NewRequest(context.Background(), "GET", "https://localhost")
	require.NoError(t, err)
	_, err = pl.Do(req)
	require.NoError(t, err)
	require.True(t, authenticated, "policy should have authenticated")
}

func TestChallengePolicyDisk(t *testing.T) {
	accessToken := "***"
	diskResource := "https://disk.azure.com/"
	diskScope := "https://disk.azure.com//.default"
	challenge := `Bearer authorization_uri="https://login.microsoftonline.com/{tenant}", resource_id="{storageResource}"`

	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", strings.ReplaceAll(challenge, "{storageResource}", diskResource)),
		mock.WithStatusCode(401),
	)
	srv.AppendResponse(
		mock.WithStatusCode(200),
	)
	attemptedAuthentication := false
	authenticated := false
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		if attemptedAuthentication {
			authenticated = true
			require.Equal(t, []string{diskScope}, tro.Scopes)
			return azcore.AccessToken{Token: accessToken, ExpiresOn: time.Now().Add(time.Hour)}, nil
		}
		attemptedAuthentication = true
		return azcore.AccessToken{}, nil
	})
	p := NewStorageChallengePolicy(cred, "https://storage.azure.com/.default", false)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)
	req, err := runtime.NewRequest(context.Background(), "GET", "https://localhost")
	require.NoError(t, err)
	_, err = pl.Do(req)
	require.NoError(t, err)
	require.True(t, authenticated, "policy should have authenticated")
}

func TestParseTenant(t *testing.T) {
	actual := parseTenant("")
	require.Empty(t, actual)

	expected := "00000000-0000-0000-0000-000000000000"
	sampleURL := "https://login.microsoftonline.com/" + expected
	actual = parseTenant(sampleURL)
	require.Equal(t, expected, actual, "tenant was not properly parsed")
}

func TestParseTenantNegative(t *testing.T) {
	actual := parseTenant("")
	require.Empty(t, actual)

	expected := ""
	sampleURL := "https://login.microsoftonline.com/" + expected
	actual = parseTenant(sampleURL)
	require.Equal(t, expected, actual)

	sampleURL = ""
	actual = parseTenant(sampleURL)
	require.Equal(t, expected, actual)
}
