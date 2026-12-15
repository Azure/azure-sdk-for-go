// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && linux && !android && arm64 && musl

// Package linuxarm64musl provides the Go token callback shim for musl Linux on arm64.
package linuxarm64musl

/*
#include <features.h>

#ifdef __GLIBC__
#error "azcosmos: the musl build tag selects the linux/arm64 musl driver, but this C toolchain targets glibc; remove -tags musl"
#endif
*/
import "C"
