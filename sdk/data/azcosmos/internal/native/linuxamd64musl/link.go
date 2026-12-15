// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && linux && !android && amd64 && musl

// Package linuxamd64musl provides the Go token callback shim for musl Linux on amd64.
package linuxamd64musl

/*
#include <features.h>

#ifdef __GLIBC__
#error "azcosmos: the musl build tag selects the linux/amd64 musl driver, but this C toolchain targets glibc; remove -tags musl"
#endif
*/
import "C"
