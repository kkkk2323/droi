#!/usr/bin/env bash
# Uploads the artifacts of one platform build to the draft GitHub release,
# without SHA256SUMS: the platform jobs run in parallel, and the publish job
# writes the authoritative SHA256SUMS once every build has uploaded.
#
# Usage: scripts/upload-release.sh (from apps/native, after go tool mygo build)
# Env: GH_TOKEN, GITHUB_REF_NAME, GITHUB_REPOSITORY.
# DROI_SKIP_INSTALL_SH=1 leaves the shared install.sh to the Linux build, whose
# copy is identical.
set -euo pipefail

tag=${GITHUB_REF_NAME:?}
repo=${GITHUB_REPOSITORY:?}
version=${tag#v}
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"
slug=$(sed -n 's/.*"slug"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' mygo.json 2>/dev/null | head -n 1)
[ -n "$slug" ] || slug=droi

work=$(mktemp -d "${TMPDIR:-/tmp}/droi-upload.XXXXXX")
# shellcheck disable=SC2317  # run by the trap below
cleanup() { rm -rf "$work"; }
trap cleanup EXIT HUP INT TERM

seen=$work/seen
: > "$seen"
files=()
manifests=()
while IFS= read -r path; do
	base=$(basename "$path")
	if [ "${DROI_SKIP_INSTALL_SH:-}" = 1 ] && [ "$base" = install.sh ]; then
		continue
	fi
	# Only release assets; raw build outputs (Droi.exe, droi, droi.desktop,
	# droi.png, PKGBUILD), hidden files and SHA256SUMS never go up here.
	case "$base" in
	"$slug-$version.dmg" | \
		"$slug-$version-"*.tar.gz | \
		"$slug-"*"-to-$version-"*.delta | \
		"$slug-setup-$version-"*.exe | \
		"${slug}_${version}_"*.deb | \
		"$slug-$version-"*.rpm | \
		install.sh | install.ps1 | \
		update-*.json)
		;;
	*)
		continue
		;;
	esac
	if grep -Fxq "$base" "$seen"; then
		continue
	fi
	printf '%s\n' "$base" >> "$seen"
	case "$base" in
	update-*.json) manifests+=("$path") ;;
	*) files+=("$path") ;;
	esac
done < <(find build -mindepth 2 -maxdepth 2 -type f ! -path 'build/.*' ! -path 'build/*/.*' | LC_ALL=C sort)

if [ "${#files[@]}" -eq 0 ] && [ "${#manifests[@]}" -eq 0 ]; then
	echo "upload-release: nothing to upload under build/" >&2
	exit 1
fi

upload() {
	echo "Uploading $*"
	gh release upload "$tag" --repo "$repo" --clobber "$@"
}

if [ "${#files[@]}" -gt 0 ]; then
	upload "${files[@]}"
fi
if [ "${#manifests[@]}" -gt 0 ]; then
	upload "${manifests[@]}"
fi
