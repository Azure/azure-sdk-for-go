// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package exported

import (
	"crypto/tls"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBrowserTransportDoesNotOfferTokenBinding(t *testing.T) {
	client := &http.Client{Transport: NewTokenBindingTransport(nil, nil)}
	defer client.CloseIdleConnections()
	require.False(t, canBindWith(t, client, "https://localhost"))
	// A credential can still return a bound token when binding wasn't requested.
	cert := &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}
	_, _, err := (&transportPolicy{trans: client}).clientFor(cert)
	require.ErrorContains(t, err, "browser")
}
