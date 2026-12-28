#!/bin/sh
# Writes the authoritative SHA256SUMS of a draft release from the assets its
# build jobs uploaded, and uploads it. Runs in the publish job, the only writer
# of SHA256SUMS, after every build job has finished.
#
# Env: GH_TOKEN, GITHUB_REF_NAME, GITHUB_REPOSITORY.
set -eu

tag=${GITHUB_REF_NAME:?}
repo=${GITHUB_REPOSITORY:?}
version=${tag#v}

work=$(mktemp -d "${TMPDIR:-/tmp}/droi-sums.XXXXXX")
# shellcheck disable=SC2317  # run by the trap below
cleanup() { rm -rf "$work"; }
trap cleanup EXIT HUP INT TERM

gh release view "$tag" --repo "$repo" --json assets --jq '.assets[].name' > "$work/names"

# Assets every release carries; delta updates only exist once an earlier
# release is published.
for name in \
	"droi-$version.dmg" \
	"droi-$version-darwin-universal.tar.gz" \
	"droi-$version-windows-amd64.tar.gz" \
	"droi-setup-$version-amd64.exe" \
	"droi-$version-linux-amd64.tar.gz" \
	"droi-$version-linux-arm64.tar.gz" \
	"droi_${version}_amd64.deb" \
	"droi_${version}_arm64.deb" \
	"droi-$version-1.x86_64.rpm" \
	"droi-$version-1.aarch64.rpm" \
	install.sh install.ps1 \
	update-darwin-universal.json update-windows-amd64.json \
	update-linux-amd64.json update-linux-arm64.json \
	droi-relay-linux-amd64.gz droi-relay-linux-arm64.gz install-relay.sh
do
	if ! grep -Fxq "$name" "$work/names"; then
		echo "release-checksums: release $tag is missing $name" >&2
		exit 1
	fi
done

# Reject anything outside the release's expected assets: the required files,
# legal delta updates for this version, and an existing SHA256SUMS. Raw build
# outputs must never be published.
while IFS= read -r name; do
	case "$name" in
	"droi-$version.dmg" | \
		"droi-$version-darwin-universal.tar.gz" | \
		"droi-$version-windows-amd64.tar.gz" | \
		"droi-setup-$version-amd64.exe" | \
		"droi-$version-linux-amd64.tar.gz" | \
		"droi-$version-linux-arm64.tar.gz" | \
		"droi_${version}_amd64.deb" | \
		"droi_${version}_arm64.deb" | \
		"droi-$version-1.x86_64.rpm" | \
		"droi-$version-1.aarch64.rpm" | \
		install.sh | install.ps1 | \
		update-darwin-universal.json | update-windows-amd64.json | \
		update-linux-amd64.json | update-linux-arm64.json | \
		droi-relay-linux-amd64.gz | droi-relay-linux-arm64.gz | install-relay.sh | \
		SHA256SUMS | \
		"droi-"*"-to-$version-darwin-universal.delta" | \
		"droi-"*"-to-$version-windows-amd64.delta" | \
		"droi-"*"-to-$version-linux-amd64.delta" | \
		"droi-"*"-to-$version-linux-arm64.delta")
		;;
	*)
		echo "release-checksums: unexpected asset in $tag: $name" >&2
		exit 1
		;;
	esac
done < "$work/names"

# Everything but SHA256SUMS, the update manifests and Relay's own files has
# an entry in SHA256SUMS.
grep -Ev '^(SHA256SUMS|update-.*\.json|droi-relay-linux-.*\.gz|install-relay\.sh)$' "$work/names" | LC_ALL=C sort > "$work/expected"
if [ ! -s "$work/expected" ]; then
	echo "release-checksums: no assets to checksum in $tag" >&2
	exit 1
fi

mkdir "$work/files"
gh release download "$tag" --repo "$repo" --dir "$work/files"
missing=0
while IFS= read -r name; do
	if [ ! -f "$work/files/$name" ]; then
		echo "release-checksums: download did not produce $name" >&2
		missing=1
	fi
done < "$work/expected"
[ "$missing" -eq 0 ] || exit 1

(
	cd "$work/files"
	while IFS= read -r name; do
		sha256sum "$name"
	done < "$work/expected"
) | LC_ALL=C sort -k2 > "$work/SHA256SUMS"

expected_count=$(wc -l < "$work/expected" | tr -d ' ')
lines=$(wc -l < "$work/SHA256SUMS" | tr -d ' ')
if [ "$lines" -ne "$expected_count" ]; then
	echo "release-checksums: wrote $lines lines for $expected_count assets" >&2
	exit 1
fi
if grep -Eq ' (SHA256SUMS|update-.*\.json|droi-relay-linux-.*\.gz|install-relay\.sh)$' "$work/SHA256SUMS"; then
	echo "release-checksums: excluded asset in SHA256SUMS" >&2
	exit 1
fi
(
	cd "$work/files"
	sha256sum -c "$work/SHA256SUMS" > /dev/null
)

gh release upload "$tag" --repo "$repo" --clobber "$work/SHA256SUMS"
total=$(wc -l < "$work/names" | tr -d ' ')
echo "Wrote SHA256SUMS with $lines entries for $tag ($total assets)"
