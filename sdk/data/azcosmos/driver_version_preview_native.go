// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

// expectedNativeDriverVersion is the header and library version this build requires. The preview
// build targets the unpublished native 0.4.0 ABI (value-based feed ranges, cursor request ABI
// version 2, typed throughput options). Update nativeDriverVersion and drop this override
// when that driver is published and pinned in go.mod.
const expectedNativeDriverVersion = "0.4.0"
