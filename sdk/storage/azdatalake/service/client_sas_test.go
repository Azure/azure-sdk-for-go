// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package service_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/sas"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azdatalake/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSASURLAccountPermissions(t *testing.T) {
	cred, err := azdatalake.NewSharedKeyCredential("acct1", "ZmFrZWtleQ==")
	require.NoError(t, err)

	client, err := service.NewClientWithSharedKeyCredential("https://acct1.dfs.example.test/", cred, nil)
	require.NoError(t, err)

	resources := sas.AccountResourceTypes{Service: true, Container: true, Object: true}
	tests := []struct {
		name        string
		permissions sas.AccountPermissions
	}{
		{
			name: "all",
			permissions: sas.AccountPermissions{
				Read:                  true,
				Write:                 true,
				Delete:                true,
				DeletePreviousVersion: true,
				PermanentDelete:       true,
				List:                  true,
				Add:                   true,
				Create:                true,
				Update:                true,
				Process:               true,
				FilterByTags:          true,
				Tag:                   true,
				SetImmutabilityPolicy: true,
			},
		},
		{
			name:        "tag and filter only",
			permissions: sas.AccountPermissions{Tag: true, FilterByTags: true},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sasURL, err := client.GetSASURL(resources, test.permissions, time.Now().Add(time.Hour), nil)
			require.NoError(t, err)

			parsedURL, err := url.Parse(sasURL)
			require.NoError(t, err)

			assert.Equal(t, test.permissions.String(), parsedURL.Query().Get("sp"))
		})
	}
}
