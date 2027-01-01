// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azservicebus

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus/internal"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus/internal/amqpwrap"
	"github.com/Azure/go-amqp"
	"github.com/stretchr/testify/require"
)

func TestCalculateAcceptNextSessionTimeout(t *testing.T) {
	const maxTimeoutMilliseconds = uint32(1<<32 - 1)

	tests := []struct {
		name           string
		timeout        time.Duration
		jitterFraction float64
		expected       uint32
		ok             bool
	}{
		{
			name:    "expired",
			timeout: -time.Second,
		},
		{
			name:    "less than one millisecond",
			timeout: time.Microsecond,
		},
		{
			name:           "jitter reduces timeout below one millisecond",
			timeout:        time.Millisecond,
			jitterFraction: 1,
		},
		{
			name:     "no jitter",
			timeout:  90 * time.Second,
			expected: 90000,
			ok:       true,
		},
		{
			name:           "jitter capped at one hundred milliseconds",
			timeout:        90 * time.Second,
			jitterFraction: 1,
			expected:       89900,
			ok:             true,
		},
		{
			name:     "milliseconds capped at uint32",
			timeout:  (time.Duration(maxTimeoutMilliseconds) * time.Millisecond) + time.Hour,
			expected: maxTimeoutMilliseconds,
			ok:       true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual, ok := calculateAcceptNextSessionTimeout(test.timeout, test.jitterFraction)
			require.Equal(t, test.ok, ok)
			require.Equal(t, test.expected, actual)
		})
	}
}

type sessionRetryNamespace struct {
	internal.FakeNS
	claimErr error
	rpcErr   error
}

func (ns *sessionRetryNamespace) NegotiateClaim(ctx context.Context, path string) (context.CancelFunc, <-chan struct{}, error) {
	if ns.claimErr != nil {
		err := ns.claimErr
		ns.claimErr = nil
		return nil, nil, err
	}
	return ns.FakeNS.NegotiateClaim(ctx, path)
}

func (ns *sessionRetryNamespace) NewRPCLink(ctx context.Context, path string) (amqpwrap.RPCLink, uint64, error) {
	return nil, 0, ns.rpcErr
}

type sessionRetryReceiver struct{ internal.FakeAMQPReceiver }

func (*sessionRetryReceiver) LinkSourceFilterValue(string) any { return "session-1" }
func (*sessionRetryReceiver) Properties() map[string]any       { return nil }

func TestAcceptNextSessionConnectionRetry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		claimErr   error
		attachErr  error
		rpcErr     error
		maxRetries int32
		wantCode   Code
	}{
		{name: "recovered connection", claimErr: &amqp.ConnError{}, maxRetries: 1},
		{name: "retries disabled", claimErr: &amqp.ConnError{}, maxRetries: -1, wantCode: CodeConnectionLost},
		{name: "retry exhausted", claimErr: &amqp.ConnError{}, attachErr: &amqp.ConnError{}, maxRetries: 1, wantCode: CodeConnectionLost},
		{name: "no available session", attachErr: &amqp.Error{Condition: "com.microsoft:timeout"}, maxRetries: 1, wantCode: CodeTimeout},
		{name: "already accepted", rpcErr: &amqp.ConnError{}, maxRetries: 1, wantCode: CodeConnectionLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ns := &sessionRetryNamespace{claimErr: tc.claimErr, rpcErr: tc.rpcErr}
			attaches := 0
			ns.Session = &internal.FakeAMQPSession{
				NewReceiverFn: func(context.Context, string, *amqp.ReceiverOptions) (amqpwrap.AMQPReceiverCloser, error) {
					attaches++
					if tc.attachErr != nil {
						return nil, tc.attachErr
					}
					return &sessionRetryReceiver{}, nil
				},
			}
			client := &Client{
				namespace:    ns,
				linksMu:      &sync.Mutex{},
				links:        make(map[uint64]amqpwrap.Closeable),
				retryOptions: RetryOptions{MaxRetries: tc.maxRetries, RetryDelay: time.Millisecond},
			}

			r, err := client.AcceptNextSessionForSubscription(t.Context(), "topic", "sub", nil)
			if tc.wantCode == "" {
				require.NoError(t, err)
				require.Equal(t, "session-1", r.SessionID())
				require.NoError(t, r.Close(t.Context()))
			} else {
				var sbErr *Error
				require.ErrorAs(t, err, &sbErr)
				require.Equal(t, tc.wantCode, sbErr.Code)
				require.Nil(t, r)
			}
			if tc.maxRetries < 0 {
				require.Zero(t, attaches)
			} else {
				require.Equal(t, 1, attaches)
			}
		})
	}
}
