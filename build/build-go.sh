#!/bin/sh
# build-go.sh PROGRAM: builds cmd/PROGRAM for the target platform of the image build and
# collects the licence texts of everything linked into it under /out.
set -eu
program=$1
# The licence tool runs on the build machine, so it is built before switching to the target.
go build -o /tmp/thirdparty ./tools/thirdparty
export GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}"
pkg=github.com/rosdock/rosdock/internal/version
go build -trimpath -ldflags "-s -w -X $pkg.Version=$VERSION -X $pkg.Commit=$COMMIT" \
	-o "/out/usr/local/bin/$program" "./cmd/$program"
lic=/out/usr/share/licenses/rosdock
/tmp/thirdparty copy -o "$lic/go" "./cmd/$program"
cp LICENSE THIRD_PARTY_LICENSES "$lic/"
