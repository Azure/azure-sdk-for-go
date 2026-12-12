#!/bin/sh
# Copyright (c) Microsoft Corporation. All rights reserved.
# Licensed under the MIT License.
#
# Validates azcosmos v2 on Linux amd64 or arm64, with glibc or musl (Alpine): the build must link
# the driver archive for the host libc, a build for the other libc must fail with guidance instead
# of linking an archive built for a different ABI, and the module tests must pass against the
# linked driver.
#
# Requirements: Go matching go.mod (GOTOOLCHAIN=auto downloads it) and a C compiler for the host
# libc (gcc and musl-dev on Alpine). For example, from the repository root:
#
#   docker run --rm -v "$PWD:/src" -w /src/sdk/data/azcosmos golang:1.27-alpine \
#     sh -c 'apk add --no-cache gcc musl-dev && sh eng/scripts/test-linux.sh'
#
# Use a Debian-based golang image for glibc, and add --platform linux/arm64 for arm64. Extra
# arguments are passed to the final go test.

set -eu

cd "$(dirname "$0")/../.."

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

export CGO_ENABLED=1
arch=$(go env GOARCH)
case "$arch" in
amd64 | arm64) ;;
*) fail "unsupported GOARCH $arch; Linux support covers amd64 and arm64" ;;
esac

libc=glibc
for loader in /lib/ld-musl-*.so.1; do
	[ -e "$loader" ] && libc=musl
done
if [ "$libc" = musl ]; then
	tags=musl module="linux/$arch-musl" link="link_musl_linux_$arch.go"
	mismatch_tags= mismatch_hint="build with -tags musl"
	linkage='TestMuslBuildLinksMuslDriver|TestVerifyDriverVersion|TestNativeHeaderVersion'
else
	tags= module="linux/$arch" link="link_linux_$arch.go"
	mismatch_tags=musl mismatch_hint="remove -tags musl"
	linkage='TestVerifyDriverVersion|TestNativeHeaderVersion'
fi

echo "== $(go version), $(gcc -dumpmachine), $libc"

echo "== tags '$tags' select the $module driver"
files=$(go list -tags "$tags" -f '{{join .GoFiles " "}} {{join .CgoFiles " "}}' .)
for want in driver_native.go "$link"; do
	case " $files " in
	*" $want "*) ;;
	*) fail "tags '$tags' did not select $want: $files" ;;
	esac
done
go list -tags "$tags" -deps . | grep -qx "github.com/Azure/azure-cosmos-driver/$module" ||
	fail "tags '$tags' did not import the $module driver module"

echo "== tags '$mismatch_tags' do not link the other libc's driver"
if out=$(go build -tags "$mismatch_tags" . 2>&1); then
	fail "build with tags '$mismatch_tags' succeeded on $libc"
fi
echo "$out" | grep -q -- "$mismatch_hint" || fail "mismatched build failed without guidance: $out"

echo "== go vet -tags '$tags'"
go vet -tags "$tags" ./...

echo "== driver linkage"
out=$(go test -tags "$tags" -count=1 -run "^($linkage)\$" -v . 2>&1) ||
	fail "driver linkage tests failed: $out"
echo "$out"
echo "$out" | grep -q -- "--- PASS: TestVerifyDriverVersion" || fail "TestVerifyDriverVersion did not run"

echo "== go test -tags '$tags'"
go test -tags "$tags" -count=1 "$@" ./...

echo "PASS: $libc linux/$arch"