// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && linux && !android && arm64 && !musl

// Package linuxarm64 provides the Go token callback shim for glibc Linux on arm64.
package linuxarm64

/*
#include <features.h>

#ifndef __GLIBC__
#error "azcosmos: the linux/arm64 driver requires glibc; build with -tags musl on musl distributions such as Alpine"
#endif
*/
import "C"
