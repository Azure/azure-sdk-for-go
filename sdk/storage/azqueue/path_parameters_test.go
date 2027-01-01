// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package azqueue_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azqueue/v2"
	"github.com/stretchr/testify/require"
)

type failingTransporter struct {
	called bool
}

func (f *failingTransporter) Do(*http.Request) (*http.Response, error) {
	f.called = true
	return nil, http.ErrHandlerTimeout
}

func TestQueueClientRejectsDotSegmentMessageID(t *testing.T) {
	for _, bad := range []string{".", ".."} {
		tr := &failingTransporter{}
		client, err := azqueue.NewQueueClientWithNoCredential(
			"https://myaccount.queue.core.windows.net/myqueue",
			&azqueue.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: tr}},
		)
		require.NoError(t, err)

		_, err = client.DeleteMessage(context.Background(), bad, "pop", nil)
		require.ErrorContains(t, err, "parameter messageID cannot be '.' or '..'")
		require.False(t, tr.called)

		_, err = client.UpdateMessage(context.Background(), bad, "pop", "body", nil)
		require.ErrorContains(t, err, "parameter messageID cannot be '.' or '..'")
		require.False(t, tr.called)
	}
}
