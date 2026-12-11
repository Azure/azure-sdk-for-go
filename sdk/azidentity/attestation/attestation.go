// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package attestation

import internalattestation "github.com/Azure/azure-sdk-for-go/sdk/azidentity/internal/attestation"

func init() {
	internalattestation.Register()
}
