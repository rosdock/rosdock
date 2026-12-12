#!/bin/sh
# fetch NAME URL: downloads URL as NAME into the current directory and checks it against
# build/checksums.txt (copied to /checksums.txt in the build stage). A missing or wrong
# checksum stops the image build (threat model M-SUP-02, architecture D-37).
set -eu
name=$1
url=$2
sum=$(awk -v f="$name" '$2 == f { print $1 }' /checksums.txt)
if [ -z "$sum" ]; then
	echo "no checksum for $name in build/checksums.txt; run: go run ./tools/pins" >&2
	exit 1
fi
wget -q -O "$name" "$url"
echo "$sum  $name" | sha256sum -c -
