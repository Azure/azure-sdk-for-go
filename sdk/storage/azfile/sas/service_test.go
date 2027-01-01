// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package sas

import (
	"errors"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azfile/internal/exported"
	"github.com/stretchr/testify/require"
	"net/url"
	"testing"
	"time"
)

func TestSharePermissions_String(t *testing.T) {
	testdata := []struct {
		input    SharePermissions
		expected string
	}{
		{input: SharePermissions{Read: true}, expected: "r"},
		{input: SharePermissions{Create: true}, expected: "c"},
		{input: SharePermissions{Write: true}, expected: "w"},
		{input: SharePermissions{Delete: true}, expected: "d"},
		{input: SharePermissions{List: true}, expected: "l"},
		{input: SharePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
			List:   true,
		}, expected: "rcwdl"},
	}
	for _, c := range testdata {
		require.Equal(t, c.expected, c.input.String())
	}
}

func TestSharePermissions_Parse(t *testing.T) {
	testdata := []struct {
		input    string
		expected SharePermissions
	}{
		{expected: SharePermissions{Read: true}, input: "r"},
		{expected: SharePermissions{Create: true}, input: "c"},
		{expected: SharePermissions{Write: true}, input: "w"},
		{expected: SharePermissions{Delete: true}, input: "d"},
		{expected: SharePermissions{List: true}, input: "l"},
		{expected: SharePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
			List:   true,
		}, input: "rcwdl"},
		{expected: SharePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
			List:   true,
		}, input: "cwrdl"}, // Wrong order parses correctly
	}
	for _, c := range testdata {
		permissions, err := parseSharePermissions(c.input)
		require.Nil(t, err)
		require.Equal(t, c.expected, permissions)
	}
}

func TestSharePermissions_ParseNegative(t *testing.T) {
	_, err := parseSharePermissions("cwtrdl") // Here 't' is invalid
	require.NotNil(t, err)
	require.Contains(t, err.Error(), "116")
}

func TestFilePermissions_String(t *testing.T) {
	testdata := []struct {
		input    FilePermissions
		expected string
	}{
		{input: FilePermissions{Read: true}, expected: "r"},
		{input: FilePermissions{Create: true}, expected: "c"},
		{input: FilePermissions{Write: true}, expected: "w"},
		{input: FilePermissions{Delete: true}, expected: "d"},
		{input: FilePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
		}, expected: "rcwd"},
	}
	for _, c := range testdata {
		require.Equal(t, c.expected, c.input.String())
	}
}

func TestFilePermissions_Parse(t *testing.T) {
	testdata := []struct {
		expected FilePermissions
		input    string
	}{
		{expected: FilePermissions{Read: true}, input: "r"},
		{expected: FilePermissions{Create: true}, input: "c"},
		{expected: FilePermissions{Write: true}, input: "w"},
		{expected: FilePermissions{Delete: true}, input: "d"},
		{expected: FilePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
		}, input: "rcwd"},
		{expected: FilePermissions{
			Read:   true,
			Create: true,
			Write:  true,
			Delete: true,
		}, input: "wcrd"}, // Wrong order parses correctly
	}
	for _, c := range testdata {
		permissions, err := parseFilePermissions(c.input)
		require.Nil(t, err)
		require.Equal(t, c.expected, permissions)
	}
}

func TestFilePermissions_ParseNegative(t *testing.T) {
	_, err := parseFilePermissions("wcrdf") // Here 'f' is invalid
	require.NotNil(t, err)
	require.Contains(t, err.Error(), "102")
}

func TestGetCanonicalName(t *testing.T) {
	testdata := []struct {
		inputAccount  string
		inputShare    string
		inputFilePath string
		expected      string
	}{
		{inputAccount: "fakestorageaccount", inputShare: "fakestorageshare", expected: "/file/fakestorageaccount/fakestorageshare"},
		{inputAccount: "fakestorageaccount", inputShare: "fakestorageshare", inputFilePath: "fakestoragefile", expected: "/file/fakestorageaccount/fakestorageshare/fakestoragefile"},
		{inputAccount: "fakestorageaccount", inputShare: "fakestorageshare", inputFilePath: "fakestoragedirectory/fakestoragefile", expected: "/file/fakestorageaccount/fakestorageshare/fakestoragedirectory/fakestoragefile"},
		{inputAccount: "fakestorageaccount", inputShare: "fakestorageshare", inputFilePath: "fakestoragedirectory\\fakestoragefile", expected: "/file/fakestorageaccount/fakestorageshare/fakestoragedirectory/fakestoragefile"},
		{inputAccount: "fakestorageaccount", inputShare: "fakestorageshare", inputFilePath: "fakestoragedirectory", expected: "/file/fakestorageaccount/fakestorageshare/fakestoragedirectory"},
	}
	for _, c := range testdata {
		require.Equal(t, c.expected, getCanonicalName(c.inputAccount, c.inputShare, c.inputFilePath))
	}
}

func TestFileSignatureValues_SignWithSharedKey(t *testing.T) {
	cred, err := exported.NewSharedKeyCredential("fakeaccountname", "AKIAIOSFODNN7EXAMPLE")
	require.Nil(t, err, "error creating valid shared key credentials.")

	expiryDate, err := time.Parse("2006-01-02", "2023-07-20")
	require.Nil(t, err, "error creating valid expiry date.")

	testdata := []struct {
		object        SignatureValues
		expected      QueryParameters
		expectedError error
	}{
		{
			object:        SignatureValues{ShareName: "fakestorageshare", Permissions: "r", ExpiryTime: expiryDate},
			expected:      QueryParameters{version: Version, permissions: "r", expiryTime: expiryDate, resource: "s"},
			expectedError: nil,
		},
		{
			object:        SignatureValues{ShareName: "fakestorageshare", Permissions: "", ExpiryTime: expiryDate},
			expected:      QueryParameters{},
			expectedError: errors.New("service SAS is missing at least one of these: ExpiryTime or Permissions"),
		},
		{
			object:        SignatureValues{ShareName: "fakestorageshare", Permissions: "r", ExpiryTime: time.Time{}},
			expected:      QueryParameters{},
			expectedError: errors.New("service SAS is missing at least one of these: ExpiryTime or Permissions"),
		},
		{
			object:        SignatureValues{ShareName: "fakestorageshare", Permissions: "", ExpiryTime: time.Time{}, Identifier: "fakepolicyname"},
			expected:      QueryParameters{version: Version, resource: "s", identifier: "fakepolicyname"},
			expectedError: nil,
		},
	}
	for _, c := range testdata {
		act, err := c.object.SignWithSharedKey(cred)
		require.Equal(t, c.expectedError, err)
		// ignore signature value
		act.signature = ""
		require.Equal(t, c.expected, act)
	}
}

// TestFileSignatureValues_SignWithSharedKeyExpiredNonUTCExpiry covers the reported scenario: StartTime is unset and ExpiryTime is an
// instant that has already passed, given in UTC+09:00. The SAS must expire at that instant, not 9 hours later.
func TestFileSignatureValues_SignWithSharedKeyExpiredNonUTCExpiry(t *testing.T) {
	cred, err := exported.NewSharedKeyCredential("fakeaccountname", "AKIAIOSFODNN7EXAMPLE")
	require.NoError(t, err)

	sign := func(expiry time.Time) QueryParameters {
		qp, err := SignatureValues{
			Version:     "2020-10-02",
			Protocol:    ProtocolHTTPS,
			ExpiryTime:  expiry,
			Permissions: "r",
			ShareName:   "fakestorageshare",
			FilePath:    "fakestoragefile",
		}.SignWithSharedKey(cred)
		require.NoError(t, err)
		return qp
	}

	expiry := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	expected := sign(expiry)
	actual := sign(expiry.In(time.FixedZone("UTC+09:00", 9*60*60)))

	values, err := url.ParseQuery(actual.Encode())
	require.NoError(t, err)
	require.False(t, values.Has("st"))
	require.Equal(t, "2024-01-01T00:00:00Z", values.Get("se"))
	require.Equal(t, expected.Signature(), actual.Signature())
}

func TestFileSignatureValues_SignWithSharedKeyNonUTCTimes(t *testing.T) {
	cred, err := exported.NewSharedKeyCredential("fakeaccountname", "AKIAIOSFODNN7EXAMPLE")
	require.NoError(t, err)

	sign := func(t *testing.T, start, expiry time.Time) QueryParameters {
		t.Helper()
		qp, err := SignatureValues{
			Version:     "2020-10-02",
			Protocol:    ProtocolHTTPS,
			StartTime:   start,
			ExpiryTime:  expiry,
			Permissions: "r",
			ShareName:   "fakestorageshare",
			FilePath:    "fakestoragefile",
		}.SignWithSharedKey(cred)
		require.NoError(t, err)
		return qp
	}

	start := time.Date(2026, 10, 15, 11, 0, 0, 0, time.UTC)
	expiry := start.Add(time.Hour)
	expected := sign(t, start, expiry)
	for _, loc := range []*time.Location{time.FixedZone("UTC+09:00", 9*60*60), time.FixedZone("UTC-05:00", -5*60*60)} {
		t.Run(loc.String(), func(t *testing.T) {
			actual := sign(t, start.In(loc), expiry.In(loc))
			require.Equal(t, expected.Encode(), actual.Encode())
		})
	}
}

func TestFileSignatureValues_SignWithUserDelegationNonUTCTimes(t *testing.T) {
	sign := func(t *testing.T, loc *time.Location) QueryParameters {
		t.Helper()
		start := time.Date(2026, 10, 15, 11, 0, 0, 0, time.UTC).In(loc)
		expiry := start.Add(time.Hour)
		oid, tid, svc, ver, val := "fakeoid", "faketid", "f", "2020-02-10", "AKIAIOSFODNN7EXAMPLE"
		udc := exported.NewUserDelegationCredential("fakeaccountname", exported.UserDelegationKey{
			SignedOID:     &oid,
			SignedTID:     &tid,
			SignedStart:   &start,
			SignedExpiry:  &expiry,
			SignedService: &svc,
			SignedVersion: &ver,
			Value:         &val,
		})
		qp, err := SignatureValues{
			Version:     "2020-10-02",
			Protocol:    ProtocolHTTPS,
			StartTime:   start,
			ExpiryTime:  expiry,
			Permissions: "r",
			ShareName:   "fakestorageshare",
			FilePath:    "fakestoragefile",
		}.SignWithUserDelegation(udc)
		require.NoError(t, err)
		return qp
	}

	expected := sign(t, time.UTC)
	for _, loc := range []*time.Location{time.FixedZone("UTC+09:00", 9*60*60), time.FixedZone("UTC-05:00", -5*60*60)} {
		t.Run(loc.String(), func(t *testing.T) {
			actual := sign(t, loc)
			require.Equal(t, expected.Encode(), actual.Encode())
		})
	}
}

func TestFileSignatureValues_SignWithSharedKeyNewline(t *testing.T) {
	cred, err := exported.NewSharedKeyCredential("fakeaccountname", "AKIAIOSFODNN7EXAMPLE")
	require.NoError(t, err)

	testdata := []struct {
		desc string
		set  func(*SignatureValues)
	}{
		{"Identifier", func(v *SignatureValues) { v.Identifier = "a\nb" }},
		{"FilePath", func(v *SignatureValues) { v.FilePath = "a\nb" }},
		{"ContentType", func(v *SignatureValues) { v.ContentType = "a\nb" }},
	}

	for _, c := range testdata {
		t.Run(c.desc, func(t *testing.T) {
			v := SignatureValues{
				ExpiryTime:  time.Date(2026, 10, 15, 11, 0, 0, 0, time.UTC),
				Permissions: "r",
				ShareName:   "fakestorageshare",
				FilePath:    "fakestoragefile",
			}
			c.set(&v)
			_, err := v.SignWithSharedKey(cred)
			require.ErrorIs(t, err, errNewlineInSigningField)
		})
	}
}

func TestFileSignatureValues_SignWithUserDelegationNewline(t *testing.T) {
	start := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	expiry := start.Add(time.Hour)
	oid, tid, svc, ver, val := "fakeoid", "faketid", "f", "2020-02-10", "AKIAIOSFODNN7EXAMPLE"
	udc := exported.NewUserDelegationCredential("fakeaccountname", exported.UserDelegationKey{
		SignedOID:     &oid,
		SignedTID:     &tid,
		SignedStart:   &start,
		SignedExpiry:  &expiry,
		SignedService: &svc,
		SignedVersion: &ver,
		Value:         &val,
	})

	testdata := []struct {
		desc string
		set  func(*SignatureValues)
	}{
		{"FilePath", func(v *SignatureValues) { v.FilePath = "a\nb" }},
		{"SignedDelegatedUserObjectID", func(v *SignatureValues) { v.SignedDelegatedUserObjectID = "a\nb" }},
		{"ContentType", func(v *SignatureValues) { v.ContentType = "a\nb" }},
	}

	for _, c := range testdata {
		t.Run(c.desc, func(t *testing.T) {
			v := SignatureValues{
				ExpiryTime:  time.Date(2026, 10, 15, 11, 0, 0, 0, time.UTC),
				Permissions: "r",
				ShareName:   "fakestorageshare",
				FilePath:    "fakestoragefile",
			}
			c.set(&v)
			_, err := v.SignWithUserDelegation(udc)
			require.ErrorIs(t, err, errNewlineInSigningField)
		})
	}
}
