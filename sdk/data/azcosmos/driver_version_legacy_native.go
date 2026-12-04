// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

// expectedNativeDriverVersion is the header and library version this build requires. The default
// build links the published driver pinned by nativeDriverVersion.
const expectedNativeDriverVersion = nativeDriverVersion
