#!/bin/sh
# Builds Afterlife for every kind of computer it might run on, into dist/.
#
#   sh deploy/build.sh v0.1.0
set -eu
cd "$(dirname "$0")/.."
version=${1:-}
rm -rf dist
mkdir dist
for to in linux/arm64 linux/arm linux/amd64 linux/386 darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 freebsd/amd64; do
	os=${to%/*} arch=${to#*/} end=
	[ "$os" != windows ] || end=.exe
	echo "$os $arch"
	# GOARM=6 also runs on the oldest Raspberry Pi.
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOARM=6 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/afterlife-$os-$arch$end" ./cmd/afterlife
done
cp LICENSE THIRD_PARTY_NOTICES.txt dist/
cd dist
if command -v sha256sum >/dev/null; then sha256sum afterlife-*; else shasum -a 256 afterlife-*; fi >checksums.txt
cat checksums.txt
