// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/shared"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	internalexported "github.com/Azure/azure-sdk-for-go/sdk/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/stretchr/testify/require"
)

func testRetryOptions() *policy.RetryOptions {
	return &policy.RetryOptions{
		RetryDelay: time.Millisecond,
	}
}

func TestRetryPolicy_ResponseClassifierError(t *testing.T) {
	for _, nonRetriable := range []bool{false, true} {
		t.Run(fmt.Sprint(nonRetriable), func(t *testing.T) {
			srv, close := mock.NewServer()
			defer close()
			srv.SetResponse()
			cause := errors.New("response body read failed")
			classifications := 0
			req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
			require.NoError(t, err)
			req.SetOperationValue(internalexported.ResponseClassifier(func(*http.Response) (bool, error) {
				classifications++
				if classifications == 1 {
					if nonRetriable {
						return false, errorinfo.NonRetriableError(cause)
					}
					return false, cause
				}
				return false, nil
			}))
			pl := NewPipeline("", "", PipelineOptions{}, &policy.ClientOptions{
				Transport: srv, Retry: policy.RetryOptions{MaxRetries: 1, RetryDelay: -1},
			})
			res, err := pl.Do(req)
			if nonRetriable {
				require.ErrorIs(t, err, cause)
				require.Nil(t, res)
				require.Equal(t, 1, srv.Requests())
			} else {
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.Equal(t, 2, srv.Requests())
			}
		})
	}
}

func TestRetryPolicySuccess(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetResponse(mock.WithStatusCode(http.StatusOK))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if body.rcount > 0 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyFailOnStatusCode(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetResponse(mock.WithStatusCode(http.StatusInternalServerError))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != defaultMaxRetries+1 {
		t.Fatalf("wrong request count, got %d expected %d", r, defaultMaxRetries+1)
	}
	if body.rcount != defaultMaxRetries {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyFailOnStatusCodeRespBodyPreserved(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	const respBody = "response body"
	srv.SetResponse(mock.WithStatusCode(http.StatusInternalServerError), mock.WithBody([]byte(respBody)))
	// add a per-request policy that reads and restores the request body.
	// this is to simulate how something like httputil.DumpRequest works.
	pl := exported.NewPipeline(nil, srv, exported.PolicyFunc(func(r *policy.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Raw().Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Raw().Body = io.NopCloser(bytes.NewReader(b))
		return r.Next()
	}), NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != defaultMaxRetries+1 {
		t.Fatalf("wrong request count, got %d expected %d", r, defaultMaxRetries+1)
	}
	if body.rcount != defaultMaxRetries {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
	// ensure response body hasn't been drained
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != respBody {
		t.Fatalf("unexpected response body: %s", string(b))
	}
}

func TestRetryPolicySuccessWithRetry(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse(mock.WithStatusCode(http.StatusInternalServerError))
	srv.AppendResponse()
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != 3 {
		t.Fatalf("wrong retry count, got %d expected %d", r, 3)
	}
	if body.rcount != 2 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicySuccessRetryWithNilResponse(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse(mock.WithStatusCode(http.StatusInternalServerError))
	srv.AppendResponse()
	nilInjector := &nilRespInjector{
		t: srv,
		r: []int{2}, // send a nil on the second request
	}
	pl := exported.NewPipeline(nil, nilInjector, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != 3 {
		t.Fatalf("wrong retry count, got %d expected %d", r, 3)
	}
	if body.rcount != 3 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyNoRetries(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse(mock.WithStatusCode(http.StatusInternalServerError))
	srv.AppendResponse()
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(&policy.RetryOptions{MaxRetries: -1}))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != 1 {
		t.Fatalf("wrong try count, got %d expected %d", r, 1)
	}
}

func TestRetryPolicyNoDelay(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprintf("override=%t", override), func(t *testing.T) {
			srv, close := mock.NewServer()
			defer close()
			srv.RepeatResponse(2, mock.WithStatusCode(http.StatusInternalServerError))
			srv.AppendResponse(mock.WithStatusCode(http.StatusOK))

			options := policy.RetryOptions{MaxRetries: 2, RetryDelay: -1}
			clientOptions := options
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if override {
				clientOptions.RetryDelay = time.Hour
				ctx = policy.WithRetryOptions(ctx, options)
			}
			pl := NewPipeline("test", "v1.0.0", PipelineOptions{}, &policy.ClientOptions{
				Transport: srv,
				Retry:     clientOptions,
			})
			req, err := NewRequest(ctx, http.MethodGet, srv.URL())
			require.NoError(t, err)

			resp, err := pl.Do(req)
			require.NoError(t, err)
			require.NotNil(t, resp)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Equal(t, 3, srv.Requests())
		})
	}
}

func TestRetryPolicyUnlimitedRetryDelay(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse(mock.WithStatusCode(http.StatusInternalServerError))
	srv.AppendResponse()
	opt := testRetryOptions()
	opt.MaxRetryDelay = -1
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(opt))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != 3 {
		t.Fatalf("wrong try count, got %d expected %d", r, 3)
	}
}

func TestRetryPolicyFailOnError(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	fakeErr := errors.New("bogus error")
	srv.SetError(fakeErr)
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodPost, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if !errors.Is(err, fakeErr) {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatal("unexpected response")
	}
	if r := srv.Requests(); r != defaultMaxRetries+1 {
		t.Fatalf("wrong request count, got %d expected %d", r, defaultMaxRetries+1)
	}
	if body.rcount != defaultMaxRetries {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicySuccessWithRetryComplex(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendError(errors.New("bogus error"))
	srv.AppendResponse(mock.WithStatusCode(http.StatusInternalServerError))
	srv.AppendResponse(mock.WithStatusCode(http.StatusAccepted))
	pl := exported.NewPipeline(nil, srv, exported.PolicyFunc(includeResponsePolicy), NewRetryPolicy(testRetryOptions()))
	var respFromCtx *http.Response
	ctxWithResp := WithCaptureResponse(context.Background(), &respFromCtx)
	req, err := NewRequest(ctxWithResp, http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if respFromCtx != resp {
		t.Fatal("response from context doesn't match returned response")
	}
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != defaultMaxRetries+1 {
		t.Fatalf("wrong request count, got %d expected %d", r, defaultMaxRetries+1)
	}
	if body.rcount != defaultMaxRetries {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyRequestTimedOut(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetError(errors.New("bogus error"))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	req, err := NewRequest(ctx, http.MethodPost, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatal("unexpected response")
	}
	if body.rcount > 0 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

type fatalError struct {
	s string
}

func (f *fatalError) Error() string {
	return f.s
}

func (*fatalError) NonRetriable() {
	// marker method
}

var _ errorinfo.NonRetriable = (*fatalError)(nil)

func TestRetryPolicyIsNotRetriable(t *testing.T) {
	theErr := &fatalError{s: "it's dead Jim"}
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendError(theErr)
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = pl.Do(req)
	if err == nil {
		t.Fatal("unexpected nil error")
	}
	if !errors.Is(err, theErr) {
		t.Fatalf("unexpected error type: got %v wanted %v", err, theErr)
	}
	if r := srv.Requests(); r != 2 {
		t.Fatalf("wrong retry count, got %d expected %d", r, 3)
	}
}

func TestWithRetryOptions(t *testing.T) {
	ctx := WithRetryOptions(context.Background(), policy.RetryOptions{
		MaxRetries: math.MaxInt32,
	})
	if ctx == nil {
		t.Fatal("nil context")
	}
	raw := ctx.Value(shared.CtxWithRetryOptionsKey{})
	opts, ok := raw.(policy.RetryOptions)
	if !ok {
		t.Fatalf("unexpected type %T", raw)
	}
	if opts.MaxRetries != math.MaxInt32 {
		t.Fatalf("unexpected value %d", opts.MaxRetries)
	}
}

func TestWithRetryOptionsE2E(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.RepeatResponse(9, mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse(mock.WithStatusCode(http.StatusOK))
	defaultOptions := testRetryOptions()
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(defaultOptions))
	customOptions := *defaultOptions
	customOptions.MaxRetries = 10
	customOptions.MaxRetryDelay = 200 * time.Millisecond
	retryCtx := WithRetryOptions(context.Background(), customOptions)
	req, err := NewRequest(retryCtx, http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if body.rcount != int(customOptions.MaxRetries-1) {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyFailOnErrorNoDownload(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	fakeErr := errors.New("bogus error")
	srv.SetError(fakeErr)
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()))
	req, err := NewRequest(context.Background(), http.MethodPost, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	SkipBodyDownload(req)
	resp, err := pl.Do(req)
	if !errors.Is(err, fakeErr) {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatal("unexpected response")
	}
	if r := srv.Requests(); r != defaultMaxRetries+1 {
		t.Fatalf("wrong request count, got %d expected %d", r, defaultMaxRetries+1)
	}
}

func TestRetryPolicySuccessNoDownload(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetResponse(mock.WithStatusCode(http.StatusOK), mock.WithBody([]byte("response body")))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	SkipBodyDownload(req)
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	require.NoError(t, resp.Body.Close())
}

func TestRetryPolicySuccessNoDownloadNoBody(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetResponse(mock.WithStatusCode(http.StatusOK))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	SkipBodyDownload(req)
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	require.NoError(t, resp.Body.Close())
}

func TestRetryPolicySuccessWithRetryReadingResponse(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithBodyReadError())
	srv.AppendResponse(mock.WithBodyReadError())
	srv.AppendResponse()
	pl := newTestPipeline(&policy.ClientOptions{Transport: srv, Retry: *testRetryOptions()})
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if r := srv.Requests(); r != 3 {
		t.Fatalf("wrong retry count, got %d expected %d", r, 3)
	}
	if body.rcount != 2 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicyRequestTimedOutTooSlow(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.SetResponse(mock.WithSlowResponse(5 * time.Second))
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	req, err := NewRequest(ctx, http.MethodPost, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatal("unexpected response")
	}
	if body.rcount > 0 {
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicySuccessWithPerTryTimeout(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithSlowResponse(5 * time.Second))
	srv.AppendResponse(mock.WithStatusCode(http.StatusOK))
	opt := testRetryOptions()
	opt.TryTimeout = 1 * time.Second
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(opt))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := newRewindTrackingBody("stuff")
	if err := req.SetBody(body, "text/plain"); err != nil {
		t.Fatal(err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	if body.rcount != 1 {
		// should have been rewound once due to per-try timeout
		t.Fatalf("unexpected rewind count: %d", body.rcount)
	}
	if !body.closed {
		t.Fatal("request body wasn't closed")
	}
}

func TestRetryPolicySuccessWithPerTryTimeoutNoRetry(t *testing.T) {
	// ensure that the size of the payload is larger than the read buffer
	// on the underlying transport (defaults to 4KB).  this will ensure
	// that the writes will hit the network again so the bug will repro.
	const bodySize = 1024 * 8
	largeBody := make([]byte, bodySize)
	for i := 0; i < bodySize; i++ {
		largeBody[i] = byte(i % 256)
	}
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusOK), mock.WithBody(largeBody))
	opt := testRetryOptions()
	opt.TryTimeout = 10 * time.Second
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(opt))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	require.NoError(t, resp.Body.Close())
	require.Equal(t, largeBody, body)
}

func TestRetryPolicySuccessWithPerTryTimeoutNoRetryWithBodyDownload(t *testing.T) {
	// ensure that the size of the payload is larger than the read buffer
	// on the underlying transport (defaults to 4KB).  this will ensure
	// that the writes will hit the network again so the bug will repro.
	const bodySize = 1024 * 8
	largeBody := make([]byte, bodySize)
	for i := 0; i < bodySize; i++ {
		largeBody[i] = byte(i % 256)
	}
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusOK), mock.WithBody(largeBody))
	opt := testRetryOptions()
	opt.TryTimeout = 10 * time.Second
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(opt), exported.PolicyFunc(bodyDownloadPolicy))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp, err := pl.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	require.NoError(t, resp.Body.Close())
	require.Equal(t, largeBody, body)
}

func TestRetryPolicyWithShouldRetryNoRetry(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))

	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(&policy.RetryOptions{
		RetryDelay: time.Millisecond,
		ShouldRetry: func(r *http.Response, err error) bool {
			return r.StatusCode != http.StatusRequestTimeout
		},
	}))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)
	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.EqualValues(t, http.StatusRequestTimeout, resp.StatusCode)
	require.EqualValues(t, 1, srv.Requests())
}

func TestRetryPolicyWithShouldRetryRetry(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse()

	shouldRetryCalled := false
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(&policy.RetryOptions{
		RetryDelay: time.Millisecond,
		ShouldRetry: func(r *http.Response, err error) bool {
			shouldRetryCalled = true
			return r.StatusCode == http.StatusRequestTimeout
		},
	}))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)
	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.True(t, shouldRetryCalled)
	require.EqualValues(t, http.StatusOK, resp.StatusCode)
	require.EqualValues(t, 2, srv.Requests())
}

func TestPipelineNoRetryOn429(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	// initial response is throttling with a long retry-after delay, it should not trigger a retry
	srv.AppendResponse(mock.WithStatusCode(http.StatusTooManyRequests), mock.WithHeader(shared.HeaderRetryAfter, "300"))
	perRetryPolicy := countingPolicy{}
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(nil), &perRetryPolicy)
	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, 1, perRetryPolicy.count)
}

func TestPipelineRetryOn429(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusTooManyRequests), mock.WithHeader(shared.HeaderRetryAfter, "1"))
	srv.AppendResponse(mock.WithStatusCode(http.StatusTooManyRequests), mock.WithHeader(shared.HeaderRetryAfter, "1"))
	srv.AppendResponse(mock.WithStatusCode(http.StatusOK))
	perRetryPolicy := countingPolicy{}
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)
	opt := testRetryOptions()
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(opt), &perRetryPolicy)
	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, 3, perRetryPolicy.count)
}

type bodyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f bodyRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type countedBody struct {
	io.ReadSeekCloser
	closes int
}

func (b *countedBody) Close() error {
	b.closes++
	return b.ReadSeekCloser.Close()
}

func TestRetryPolicyRedirectBody(t *testing.T) {
	const payload = "redirect then retry"
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprintf("custom_GetBody_%t", custom), func(t *testing.T) {
			original := &countedBody{ReadSeekCloser: exported.NopCloser(strings.NewReader(payload))}
			raw, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.test/start", original)
			require.NoError(t, err)
			var replays []*countedBody
			if custom {
				raw.GetBody = func() (io.ReadCloser, error) {
					b := &countedBody{ReadSeekCloser: exported.NopCloser(strings.NewReader(payload))}
					replays = append(replays, b)
					return b, nil
				}
			}
			req, err := NewRequestFromRequest(raw)
			require.NoError(t, err)
			sends := 0
			client := &http.Client{Transport: bodyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				sends++
				data, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Equal(t, payload, string(data))
				require.NoError(t, r.Body.Close())
				require.Zero(t, original.closes, "the operation still owns the source stream")
				res := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody}
				switch sends {
				case 1, 3:
					require.Equal(t, "/start", r.URL.Path)
					res.StatusCode = http.StatusTemporaryRedirect
					res.Header.Set("Location", "/redirect")
				case 2, 4:
					require.Equal(t, "/redirect", r.URL.Path)
					if sends == 2 {
						res.StatusCode = http.StatusServiceUnavailable
					}
				}
				return res, nil
			})}
			pl := exported.NewPipeline(nil, client, NewRetryPolicy(&policy.RetryOptions{MaxRetries: 1, RetryDelay: -1}))
			res, err := pl.Do(req)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.StatusCode)
			require.NoError(t, res.Body.Close())
			require.Equal(t, 4, sends)
			require.Equal(t, 1, original.closes)
			if custom {
				require.Len(t, replays, 2)
				for _, b := range replays {
					require.Equal(t, 1, b.closes)
				}
			}
		})
	}
}

func TestRetryPolicyAttemptBody(t *testing.T) {
	original := &countedBody{ReadSeekCloser: exported.NopCloser(strings.NewReader("original"))}
	replacement := &countedBody{ReadSeekCloser: exported.NopCloser(strings.NewReader("replacement"))}
	req, err := NewRequest(t.Context(), http.MethodPost, "https://example.test")
	require.NoError(t, err)
	require.NoError(t, req.SetBody(original, "text/plain"))
	failure := errors.New("send failed")
	tries := 0
	pl := exported.NewPipeline(nil, nil, NewRetryPolicy(&policy.RetryOptions{MaxRetries: 1, RetryDelay: -1}), exported.PolicyFunc(func(r *policy.Request) (*http.Response, error) {
		tries++
		body := r.Body()
		require.Same(t, original, body)
		require.Equal(t, "text/plain", r.Raw().Header.Get("Content-Type"))
		if tries == 1 {
			require.NoError(t, r.SetBody(replacement, "test/replacement"))
			require.NoError(t, r.RewindBody())
			data, err := io.ReadAll(r.Raw().Body)
			require.NoError(t, err)
			require.Equal(t, "replacement", string(data))
			require.Equal(t, "test/replacement", r.Raw().Header.Get("Content-Type"))
			require.NoError(t, r.Raw().Body.Close())
			require.Equal(t, 1, replacement.closes)
		} else {
			// A policy can remove and then restore the body during this try.
			require.NoError(t, r.SetBody(nil, ""))
			require.Nil(t, r.Body())
			require.Nil(t, r.Raw().Body)
			require.Nil(t, r.Raw().GetBody)
			require.Empty(t, r.Raw().Header.Get("Content-Type"))
			require.NoError(t, r.SetBody(body, "text/plain"))
			require.NoError(t, r.RewindBody())
			data, err := io.ReadAll(r.Raw().Body)
			require.NoError(t, err)
			require.Equal(t, "original", string(data))
			require.NoError(t, r.Raw().Body.Close())
		}
		require.Zero(t, original.closes)
		return nil, failure
	}))
	res, err := pl.Do(req)
	require.ErrorIs(t, err, failure)
	require.Nil(t, res)
	require.Equal(t, 2, tries)
	require.Equal(t, 1, original.closes)
	require.Same(t, original, req.Body())
}

func TestRetryPolicyValueBody(t *testing.T) {
	for _, tag := range []any{[]byte{}, math.NaN()} {
		source := &countedBody{ReadSeekCloser: exported.NopCloser(strings.NewReader("body"))}
		req, err := NewRequest(t.Context(), http.MethodPost, "https://example.test")
		require.NoError(t, err)
		// The body is a valid ReadSeekCloser even when Go equality can't identify it.
		require.NoError(t, req.SetBody(struct {
			io.ReadSeekCloser
			tag any
		}{source, tag}, "text/plain"))
		pl := exported.NewPipeline(nil, nil, NewRetryPolicy(nil), exported.PolicyFunc(func(r *policy.Request) (*http.Response, error) {
			saved := r.Body()
			require.NoError(t, r.SetBody(nil, ""))
			require.NoError(t, r.SetBody(saved, "text/plain"))
			require.NoError(t, r.Raw().Body.Close())
			require.Zero(t, source.closes)
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}))
		_, err = pl.Do(req)
		require.NoError(t, err)
		require.Equal(t, 1, source.closes)
	}
}

func TestRetryPolicySuccessWithRetryPreserveHeaders(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusRequestTimeout))
	srv.AppendResponse()
	pl := exported.NewPipeline(nil, srv, NewRetryPolicy(testRetryOptions()), exported.PolicyFunc(challengeLikePolicy))
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)
	body := newRewindTrackingBody("stuff")
	require.NoError(t, req.SetBody(body, "text/plain"))
	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.EqualValues(t, http.StatusOK, resp.StatusCode)
	require.EqualValues(t, 2, srv.Requests())
	require.EqualValues(t, 1, body.rcount)
	require.True(t, body.closed)
}

func challengeLikePolicy(req *policy.Request) (*http.Response, error) {
	if req.Body() == nil {
		return nil, errors.New("request body wasn't restored")
	}
	if req.Raw().Header.Get("content-type") != "text/plain" {
		return nil, errors.New("content-type header wasn't restored")
	}

	// remove the body and header. the retry policy should restore them
	if err := req.SetBody(nil, ""); err != nil {
		return nil, err
	}
	return req.Next()
}

func newRewindTrackingBody(s string) *rewindTrackingBody {
	// there are two rewinds that happen before rewinding for a retry
	// 1. to get the body's size in SetBody()
	// 2. the first call to Do() in the retry policy
	// to offset this we init rcount with -2 so rcount is only > 0 on a rewind due to a retry
	return &rewindTrackingBody{
		body:   strings.NewReader(s),
		rcount: -2,
	}
}

// used to track the number of times a request body has been rewound
type rewindTrackingBody struct {
	body   *strings.Reader
	closed bool // indicates if the body was closed
	rcount int  // number of times a rewind happened
}

func (r *rewindTrackingBody) Close() error {
	r.closed = true
	return nil
}

func (r *rewindTrackingBody) Read(b []byte) (int, error) {
	return r.body.Read(b)
}

func (r *rewindTrackingBody) Seek(offset int64, whence int) (int64, error) {
	if offset == 0 && whence == io.SeekStart {
		r.rcount++
	}
	return r.body.Seek(offset, whence)
}

// used to inject a nil response
type nilRespInjector struct {
	t policy.Transporter
	c int   // the current request number
	r []int // the list of request numbers to return a nil response (one-based)
}

func (n *nilRespInjector) Do(req *http.Request) (*http.Response, error) {
	n.c++
	// check if current request number n.c is in n.r
	for _, v := range n.r {
		if v == n.c {
			return nil, nil
		}
	}
	return n.t.Do(req)
}

func BenchmarkCalcDelay_defaultSettings(b *testing.B) {
	retryOptions := policy.RetryOptions{}
	setDefaults(&retryOptions)

	for b.Loop() {
		calcDelay(retryOptions, 32)
	}
}

func BenchmarkCalcDelay_overflow(b *testing.B) {
	retryOptions := policy.RetryOptions{
		RetryDelay:    1,
		MaxRetryDelay: math.MaxInt64,
	}
	setDefaults(&retryOptions)

	for b.Loop() {
		calcDelay(retryOptions, 100)
	}
}

func TestCalcDelay(t *testing.T) {
	requireWithinJitter := func(t testing.TB, expected, actual time.Duration) {
		lower, upper := float64(expected)*0.8, float64(expected)*1.3
		require.Truef(
			t, float64(actual) >= lower && float64(actual) <= upper,
			"%.2f not within jitter of %.2f", actual.Seconds(), expected.Seconds(),
		)
	}

	t.Run("default delay", func(t *testing.T) {
		retryOptions := policy.RetryOptions{}
		setDefaults(&retryOptions)
		require.Equal(t, 800*time.Millisecond, retryOptions.RetryDelay)
		requireWithinJitter(t, retryOptions.RetryDelay, calcDelay(retryOptions, 1))
	})

	t.Run("no delay", func(t *testing.T) {
		for _, retryDelay := range []time.Duration{-1, -time.Second, math.MinInt64} {
			for _, maxRetryDelay := range []time.Duration{0, time.Second, -1} {
				retryOptions := policy.RetryOptions{
					RetryDelay:    retryDelay,
					MaxRetryDelay: maxRetryDelay,
				}
				setDefaults(&retryOptions)
				require.Zero(t, retryOptions.RetryDelay)

				for _, try := range []int32{1, 2, 62, 63, math.MaxInt32} {
					require.Zero(t, calcDelay(retryOptions, try),
						"RetryDelay=%s, MaxRetryDelay=%s, try=%d", retryDelay, maxRetryDelay, try)
				}
			}
		}
	})

	t.Run("basic cases", func(t *testing.T) {
		retryOptions := policy.RetryOptions{
			RetryDelay:    1 * time.Second,
			MaxRetryDelay: 30 * time.Second,
		}
		setDefaults(&retryOptions)

		for i := int32(1); i <= 5; i++ {
			delay := float64(calcDelay(retryOptions, i))
			expected := float64((1<<i - 1) * int64(retryOptions.RetryDelay))
			requireWithinJitter(
				t, time.Duration(expected), time.Duration(delay),
			)
		}
		for i := int32(6); i < 100; i++ {
			require.Equal(
				t,
				calcDelay(retryOptions, i),
				retryOptions.MaxRetryDelay,
			)
		}
	})

	t.Run("overflow", func(t *testing.T) {
		retryOptions := policy.RetryOptions{
			RetryDelay:    1,
			MaxRetryDelay: math.MaxInt64,
		}
		setDefaults(&retryOptions)

		for i := int32(63); i < 100000; i++ {
			requireWithinJitter(
				t, math.MaxInt64, calcDelay(retryOptions, i),
			)
		}
	})
}

type retryLoggingChecker struct {
	count int32
}

func (r *retryLoggingChecker) Do(req *policy.Request) (*http.Response, error) {
	if r.count > 0 {
		var opValues logPolicyOpValues
		req.OperationValue(&opValues)
		if reflect.ValueOf(opValues).IsZero() {
			// the logging policy is after us. so it should have populated logPolicyOpValues
			return nil, errors.New("unexpected zero-value for logPolicyOpValues")
		}

		// verify that the logging policy is updating the try in opValues
		if r.count != opValues.try {
			return nil, fmt.Errorf("expected count %d, got %d", r.count, opValues.try)
		}
	}
	r.count++
	return req.Next()
}

func TestRetryPolicyWithLoggingChecker(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	srv.AppendResponse(mock.WithBodyReadError())
	srv.AppendResponse(mock.WithBodyReadError())
	srv.AppendResponse()
	pl := newTestPipeline(&policy.ClientOptions{
		Transport: srv, Retry: *testRetryOptions(),
		PerRetryPolicies: []policy.Policy{&retryLoggingChecker{}},
	})
	req, err := NewRequest(context.Background(), http.MethodGet, srv.URL())
	require.NoError(t, err)

	body := newRewindTrackingBody("stuff")
	require.NoError(t, req.SetBody(body, "text/plain"))

	resp, err := pl.Do(req)
	require.NoError(t, err)
	require.EqualValues(t, http.StatusOK, resp.StatusCode)
	require.EqualValues(t, 3, srv.Requests())
	require.EqualValues(t, 2, body.rcount)
	require.True(t, body.closed)
}
