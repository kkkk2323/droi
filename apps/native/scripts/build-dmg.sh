#!/bin/sh
# Builds the macOS disk image on Linux, as mygo build does on macOS: the app
# beside an Applications link, the Finder layout and volume icon, in an HFS+
# volume compressed to LZMA UDIF, signed with the same certificate as the app.
# Its SHA-256 is added to (or replaces its line in) SHA256SUMS.
#
# Usage: scripts/build-dmg.sh [app] [dmg]
# Defaults: <out>/darwin-universal/<name>.app and <slug>-<version>.dmg in the
# same directory, with <out> from mygo.json. Run from apps/native.
# Needs mkfs.hfsplus (hfsprogs), hfsplus and dmg (libdmg-hfsplus; set
# DROI_HFSPLUS and DROI_DMG to their paths), Go (for gen-dsstore), and the
# signing variables of sign-macos.sh (DROI_MACOS_P12, DROI_MACOS_P12_PASSWORD_FILE,
# DROI_RCODESIGN, DROI_REQUIREMENTS).
set -eu

if [ "$(uname -s)" = Darwin ]; then
	echo "build-dmg: mygo build makes the disk image on macOS; run this script on Linux" >&2
	exit 1
fi

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
project_dir=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$project_dir"
# mkfs.hfsplus is in sbin, which some minimal environments leave out of PATH.
PATH="${PATH}:/usr/sbin:/sbin"
export PATH

json=mygo.json
field() { sed -n "s/.*\"$1\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p" "$json" | head -n 1; }
name=$(field name)
slug=$(field slug)
version=$(field version)
out=$(field out)
volume=$(field dmgTitle)
[ -n "$name" ] || { echo "build-dmg: no name in $json" >&2; exit 1; }
[ -n "$slug" ] || slug=$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]')
[ -n "$version" ] || { echo "build-dmg: no version in $json" >&2; exit 1; }
[ -n "$out" ] || out=build
[ -n "$volume" ] || volume=$name

app=${1:-"$out/darwin-universal/$name.app"}
dmg=${2:-"$(dirname "$app")/$slug-$version.dmg"}

if [ ! -d "$app/Contents" ]; then
	echo "build-dmg: no app bundle at $app" >&2
	exit 1
fi
if [ -z "${DROI_MACOS_P12:-}" ]; then
	echo "build-dmg: DROI_MACOS_P12 is not set; the disk image would be unsigned" >&2
	exit 1
fi

hfsplus=${DROI_HFSPLUS:-hfsplus}
dmg_tool=${DROI_DMG:-dmg}
for tool in mkfs.hfsplus go; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "build-dmg: $tool not found" >&2
		exit 1
	fi
done
for tool in "$hfsplus" "$dmg_tool"; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "build-dmg: $tool not found" >&2
		exit 1
	fi
done

work=$(mktemp -d "${TMPDIR:-/tmp}/droi-dmg.XXXXXX")
# shellcheck disable=SC2317  # run by the trap below
cleanup() { rm -rf "$work"; }
trap cleanup EXIT HUP INT TERM

stage=$work/stage
mkdir -p "$stage"
cp -a "$app" "$stage/"
ln -s /Applications "$stage/Applications"
icon="$app/Contents/Resources/AppIcon.icns"
if [ -f "$icon" ]; then
	cp "$icon" "$stage/.VolumeIcon.icns"
fi
go build -o "$work/gen-dsstore" ./scripts/gen-dsstore
"$work/gen-dsstore" "$stage/.DS_Store" "$(basename "$app")"

# Leave room for HFS+ metadata and block rounding; unused space compresses
# away in the UDIF image.
kb=$(du -sk "$stage" | awk '{print $1}')
size_mb=$(( ((kb + 1023) * 12) / 10240 + 64 ))
[ "$size_mb" -ge 64 ] || size_mb=64
raw=$work/disk.hfs
dd if=/dev/zero of="$raw" bs=1M count="$size_mb" status=none
mkfs.hfsplus -v "$volume" "$raw" >/dev/null
# clone_link keeps the Applications symlink a symlink; traverse (the default)
# would copy what it points to.
if ! "$hfsplus" --symlinks clone_link --special-modes no "$raw" addall "$stage" >"$work/hfsplus.log" 2>&1; then
	echo "build-dmg: hfsplus addall failed:" >&2
	cat "$work/hfsplus.log" >&2
	exit 1
fi

mkdir -p "$(dirname "$dmg")"
"$dmg_tool" build "$raw" "$dmg" --compression lzma --level 5 --run-sectors 2048
"$script_dir/sign-macos.sh" --dmg "$dmg"

sums=${DROI_SHA256SUMS:-"$(dirname "$(dirname "$app")")/SHA256SUMS"}
mkdir -p "$(dirname "$sums")"
sum=$(sha256sum "$dmg" | awk '{print $1}')
base=$(basename "$dmg")
tmp=$(mktemp "$(dirname "$sums")/.SHA256SUMS.XXXXXX")
if [ -f "$sums" ]; then
	awk -v name="$base" '{ if (substr($0, 67) != name) print }' "$sums" > "$tmp"
fi
printf '%s  %s\n' "$sum" "$base" >> "$tmp"
LC_ALL=C sort -k2 "$tmp" > "$tmp.sorted"
chmod 644 "$tmp.sorted"
mv "$tmp.sorted" "$sums"
rm -f "$tmp"

echo "Built $dmg"
echo "Updated $sums"
