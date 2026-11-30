// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package aztables

import (
	"encoding/base64"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSASSignatureValues(t *testing.T) {
	fakeKey := base64.StdEncoding.EncodeToString([]byte("fake-key"))
	cred, err := NewSharedKeyCredential("fake-account", fakeKey)
	require.NoError(t, err)

	startTime, err := time.Parse(time.RFC3339, "2023-11-08T15:04:05Z")
	require.NoError(t, err)

	sasValues := SASSignatureValues{
		Protocol:   SASProtocolHTTPS,
		StartTime:  startTime,
		ExpiryTime: startTime.Add(time.Hour),
		Permissions: SASPermissions{
			Read: true,
		}.String(),
		TableName: "fake-table",
	}
	sig, err := sasValues.Sign(cred)
	require.NoError(t, err)
	const expected = "se=2023-11-08T16%3A04%3A05Z&sig=WLeRe04Jnm2q7wuetbkWgFDtdWg%2BiE7RKwUSLbecPjE%3D&sp=r&spr=https&st=2023-11-08T15%3A04%3A05Z&sv=2019-02-02&tn=fake-table"
	require.EqualValues(t, expected, sig)
}

func TestSASSignatureValuesWithKeyRange(t *testing.T) {
	fakeKey := base64.StdEncoding.EncodeToString([]byte("fake-key"))
	cred, err := NewSharedKeyCredential("fake-account", fakeKey)
	require.NoError(t, err)

	startTime, err := time.Parse(time.RFC3339, "2023-11-08T15:04:05Z")
	require.NoError(t, err)

	sasValues := SASSignatureValues{
		Protocol:          SASProtocolHTTPS,
		StartTime:         startTime,
		ExpiryTime:        startTime.Add(time.Hour),
		Permissions:       SASPermissions{Read: true}.String(),
		TableName:         "fake-table",
		StartPartitionKey: "a",
		StartRowKey:       "r1",
		EndPartitionKey:   "b",
		EndRowKey:         "r9",
	}
	sig, err := sasValues.Sign(cred)
	require.NoError(t, err)

	// the key range is part of the string to sign, so it must also be sent,
	// otherwise the service computes a different signature
	qp, err := url.ParseQuery(sig)
	require.NoError(t, err)
	require.Equal(t, "a", qp.Get("spk"))
	require.Equal(t, "r1", qp.Get("srk"))
	require.Equal(t, "b", qp.Get("epk"))
	require.Equal(t, "r9", qp.Get("erk"))
}
