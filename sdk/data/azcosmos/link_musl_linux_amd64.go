// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && linux && !android && amd64 && musl

package azcosmos

import (
	_ "github.com/Azure/azure-cosmos-driver/linux/amd64-musl"
	_ "github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2/internal/native/linuxamd64musl"
)
