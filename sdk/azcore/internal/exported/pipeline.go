// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package exported

import (
	"errors"
	"net/http"
	"strings"
	"weak"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/sanitizer"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
)

// Policy represents an extensibility point for the Pipeline that can mutate the specified
// Request and react to the received Response.
// Exported as policy.Policy.
type Policy interface {
	// Do applies the policy to the specified Request.  When implementing a Policy, mutate the
	// request before calling req.Next() to move on to the next policy, and respond to the result
	// before returning to the caller.
	Do(req *Request) (*http.Response, error)
}

// Pipeline represents a primitive for sending HTTP requests and receiving responses.
// Its behavior can be extended by specifying policies during construction.
// Exported as runtime.Pipeline.
type Pipeline struct {
	policies  []Policy
	sanitizer *sanitizer.Sanitizer
}

// PipelineSanitizer returns the sanitizer associated with the pipeline.
func PipelineSanitizer(p Pipeline) *sanitizer.Sanitizer {
	return p.sanitizer
}

// Transporter represents an HTTP pipeline transport used to send HTTP requests and receive responses.
// Exported as policy.Transporter.
type Transporter interface {
	// Do sends the HTTP request and returns the HTTP response or error.
	Do(req *http.Request) (*http.Response, error)
}

// transportPolicy is the last policy in every pipeline. It selects the client for each request: the
// pipeline's transport, or a certificate-scoped client derived from it when the request's token is bound
// to a certificate (see MTLSRequest).
type transportPolicy struct {
	trans Transporter
}

func (tp *transportPolicy) Do(req *Request) (*http.Response, error) {
	if tp.trans == nil {
		return nil, errors.New("missing transporter")
	}
	trans := tp.trans
	var reconnect MTLSReconnect
	if req.OperationValue(&reconnect) && reconnect.Certificate != nil {
		// Operation values persist across retries. Retire the exact generation that was rejected,
		// even when the retry now carries a different certificate (or a bearer token).
		req.SetOperationValue(MTLSReconnect{})
		var last weak.Pointer[mtlsPool]
		if _, t := tp.bindingTransport(); t != nil && req.OperationValue(&last) {
			if pool := last.Value(); pool != nil && pool.matches(reconnect.Certificate) {
				t.retire(pool)
			}
		}
	}
	var mtls MTLSRequest
	if req.OperationValue(&mtls) && mtls.Certificate != nil {
		if !strings.EqualFold(req.Raw().URL.Scheme, "https") {
			return nil, errorinfo.NonRetriableError(errors.New("mTLS PoP requires HTTPS"))
		}
		client, pool, err := tp.clientFor(mtls.Certificate)
		if err != nil {
			return nil, errorinfo.NonRetriableError(err)
		}
		// A request can outlive its pipeline. It needn't keep a retired transport alive.
		req.SetOperationValue(weak.Make(pool))
		trans = client
	}
	resp, err := trans.Do(req.Raw())
	if err != nil {
		return nil, err
	} else if resp == nil {
		// there was no response and no error (rare but can happen)
		// this ensures the retry policy will retry the request
		return nil, errors.New("received nil response")
	}
	return resp, nil
}

// NewPipeline creates a new Pipeline object from the specified Policies.
// A nil sanitizer uses the default allow lists.
// Not directly exported, but used as part of runtime.NewPipeline().
func NewPipeline(s *sanitizer.Sanitizer, transport Transporter, policies ...Policy) Pipeline {
	if s == nil {
		s = sanitizer.New(sanitizer.Options{})
	}
	// transport policy must always be the last in the slice
	policies = append(policies, &transportPolicy{trans: transport})
	return Pipeline{
		policies:  policies,
		sanitizer: s,
	}
}

// Do is called for each and every HTTP request. It passes the request through all
// the Policy objects (which can transform the Request's URL/query parameters/headers)
// and ultimately sends the transformed HTTP request over the network.
func (p Pipeline) Do(req *Request) (*http.Response, error) {
	if req == nil {
		return nil, errors.New("request cannot be nil")
	}
	req.policies = p.policies
	return req.Next()
}
