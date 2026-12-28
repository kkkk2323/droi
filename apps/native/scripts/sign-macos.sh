#!/bin/sh
# Signs a macOS app bundle, or with --dmg a disk image.
#
# MyGo runs this as macos.signCommand for every platform. With
# DROI_MACOS_P12 and DROI_MACOS_P12_PASSWORD_FILE set (CI on Linux) it signs
# with rcodesign, the same self-signed certificate and the designated
# requirement in droi-macos.requirements, so macOS keeps the grants of
# installed copies across updates. Without them on macOS it signs with
# codesign as a local build did before signCommand: ad hoc by default, or
# with DROI_SIGN_IDENTITY (or macos.signingIdentity in mygo.json).
#
# The password never goes on a command line: openssl reads it from the
# password file, and the certificate and key it writes to a 0600 PEM in a
# private temporary directory are removed on exit.
set -eu
umask 077

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)

mode=app
if [ "${1:-}" = "--dmg" ]; then
	mode=dmg
	shift
fi
if [ "$#" -ne 1 ]; then
	echo "usage: $0 [--dmg] <path>" >&2
	exit 2
fi
target=$1

if [ -n "${DROI_MACOS_P12:-}" ]; then
	p12=$DROI_MACOS_P12
	pass_file=${DROI_MACOS_P12_PASSWORD_FILE:-}
	rcodesign=${DROI_RCODESIGN:-rcodesign}
	requirements=${DROI_REQUIREMENTS:-$script_dir/droi-macos.requirements}
	if [ ! -f "$p12" ]; then
		echo "sign-macos: DROI_MACOS_P12 is not a file: $p12" >&2
		exit 1
	fi
	if [ -z "$pass_file" ] || [ ! -f "$pass_file" ]; then
		echo "sign-macos: DROI_MACOS_P12_PASSWORD_FILE is not a file" >&2
		exit 1
	fi
	if ! command -v "$rcodesign" >/dev/null 2>&1; then
		echo "sign-macos: rcodesign not found: $rcodesign" >&2
		exit 1
	fi
	if [ "$mode" = app ] && [ ! -f "$requirements" ]; then
		echo "sign-macos: designated requirement not found: $requirements" >&2
		exit 1
	fi

	work=$(mktemp -d "${TMPDIR:-/tmp}/droi-sign.XXXXXX")
	# shellcheck disable=SC2317  # run by the trap below
	cleanup() { rm -rf "$work"; }
	trap cleanup EXIT HUP INT TERM

	pem=$work/signing.pem
	# OpenSSL 3 exports PBES2/AES-256 .p12 files by default, which rcodesign
	# 0.29.0 cannot decrypt; older exports use legacy 3DES/SHA1 and may need
	# -legacy to decrypt. Try the default first, then -legacy.
	if ! openssl pkcs12 -in "$p12" -passin "file:$pass_file" -nodes -out "$pem" 2>"$work/openssl.err"; then
		if ! openssl pkcs12 -legacy -in "$p12" -passin "file:$pass_file" -nodes -out "$pem" 2>>"$work/openssl.err"; then
			echo "sign-macos: cannot read the .p12 file with openssl:" >&2
			cat "$work/openssl.err" >&2
			exit 1
		fi
	fi
	chmod 600 "$pem"
	if ! grep -q 'BEGIN CERTIFICATE' "$pem" || ! grep -q 'PRIVATE KEY' "$pem"; then
		echo "sign-macos: the .p12 file did not yield a certificate and private key" >&2
		exit 1
	fi

	if [ "$mode" = dmg ]; then
		"$rcodesign" sign --pem-file "$pem" "$target"
	else
		"$rcodesign" sign \
			--pem-file "$pem" \
			--code-signature-flags runtime \
			--code-requirements-file "$requirements" \
			"$target"
	fi
	exit 0
fi

if [ "$(uname -s)" != Darwin ]; then
	echo "sign-macos: DROI_MACOS_P12 is not set; signing off macOS needs it" >&2
	exit 1
fi

# Local macOS build without CI credentials: the codesign call MyGo made
# before signCommand took over the app. MyGo does not pass -sign to
# signCommand, so DROI_SIGN_IDENTITY or macos.signingIdentity chooses a
# certificate, and the default is ad hoc.
identity=${DROI_SIGN_IDENTITY:-}
if [ -z "$identity" ]; then
	identity=$(sed -n 's/.*"signingIdentity"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' mygo.json 2>/dev/null | head -n 1)
fi
[ -n "$identity" ] || identity=-

if [ "$mode" = dmg ]; then
	if [ "$identity" = "-" ]; then
		exit 0
	fi
	exec codesign --force --timestamp --sign "$identity" "$target"
fi

entitlements=${DROI_ENTITLEMENTS:-}
if [ -z "$entitlements" ]; then
	entitlements=$(sed -n 's/.*"entitlements"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' mygo.json 2>/dev/null | head -n 1)
fi
set -- --force --deep --sign "$identity"
if [ "$identity" != "-" ]; then
	set -- "$@" --options runtime --timestamp
fi
if [ -n "$entitlements" ]; then
	set -- "$@" --entitlements "$entitlements"
fi
exec codesign "$@" "$target"
