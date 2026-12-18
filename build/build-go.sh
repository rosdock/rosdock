#!/bin/sh
# build-go.sh PROGRAM: builds cmd/PROGRAM for the target platform of the image build and
# collects the licence texts of everything linked into it under /out.
set -eu
program=$1
# The licence tool runs on the build machine, so it is built before switching to the target.
go build -o /tmp/thirdparty ./tools/thirdparty
export GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}"
pkg=github.com/rosdock/rosdock/internal/version
# The values go into -ldflags unquoted: a space would split them into further linker flags.
for value in "$VERSION" "$COMMIT" "${AGENT_IMAGE:-}"; do
	case $value in
	*[!A-Za-z0-9._:/@+-]*)
		echo "build-go.sh: not allowed in VERSION, COMMIT or AGENT_IMAGE: $value" >&2
		exit 1
		;;
	esac
done
# AGENT_IMAGE is set only for the server, and only by a build for the own network (D-134).
image=""
if [ -n "${AGENT_IMAGE:-}" ]; then
	image="-X $pkg.AgentImage=$AGENT_IMAGE"
fi
go build -trimpath -ldflags "-s -w -X $pkg.Version=$VERSION -X $pkg.Commit=$COMMIT $image" \
	-o "/out/usr/local/bin/$program" "./cmd/$program"
lic=/out/usr/share/licenses/rosdock
/tmp/thirdparty copy -o "$lic/go" "./cmd/$program"
cp LICENSE THIRD_PARTY_LICENSES "$lic/"
