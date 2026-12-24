// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package runtime

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultTransportCanBind(t *testing.T) {
	req, err := NewRequest(context.Background(), http.MethodGet, "https://localhost")
	require.NoError(t, err)
	var checked bool
	p := NewPipeline("test", "v1.0.0", PipelineOptions{
		PerRetry: []policy.Policy{exported.PolicyFunc(func(req *policy.Request) (*http.Response, error) {
			checked = exported.CanBind(req)
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		})},
	}, nil)
	res, err := p.Do(req)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	require.Equal(t, runtime.GOOS != "js", checked)
}

func TestBoundTransportPostSeeOther(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("requires a transport with SDK-controlled TLS")
	}
	var posts, gets atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "item", string(body))
			posts.Add(1)
			http.Redirect(w, r, "/result", http.StatusSeeOther)
			return
		}
		gets.Add(1)
	}))
	defer server.Close()
	client := &http.Client{Transport: NewTokenBindingTransport(&TokenBindingTransportOptions{
		TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig,
	})}
	defer client.CloseIdleConnections()
	req, err := NewRequest(context.Background(), http.MethodPost, server.URL)
	require.NoError(t, err)
	require.NoError(t, req.SetBody(streaming.NopCloser(strings.NewReader("item")), "text/plain"))
	req.SetOperationValue(exported.MTLSRequest{Certificate: &server.TLS.Certificates[0]})
	p := NewPipeline("test", "v1.0.0", PipelineOptions{}, &policy.ClientOptions{
		Transport: client,
		Retry: policy.RetryOptions{MaxRetries: 2, RetryDelay: -1,
			ShouldRetry: func(*http.Response, error) bool { return true }},
	})
	_, err = p.Do(req)
	require.ErrorAs(t, err, new(errorinfo.NonRetriable))
	require.EqualValues(t, 1, posts.Load(), "a redirect refusal cannot replay a completed POST")
	require.Zero(t, gets.Load())
}
