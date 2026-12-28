# Releases and in-app updates

Droi is the native app. A tag `v<version>` runs `.github/workflows/release.yml`,
which puts in one GitHub Release:

- `droi-<version>.dmg`, one app for both Apple chips (`darwin/universal`), for new installs;
- `droi-<version>-linux-amd64.tar.gz` and `-linux-arm64.tar.gz` (with a `.deb` and the
  `install.sh` each), the program for `droi host` on Linux and its signed update;
- `droi-<version>-darwin-universal.tar.gz`, the signed update, a delta update from the
  previous version (`updates.deltas` in `mygo.json`), and `update-darwin-universal.json`,
  the manifest the app checks.

The workflow builds into a draft and publishes it once every build is in, as the latest
Release: apps read the manifest from `releases/latest/download/`.

## How the app updates itself

`internal/updates` walks the update through the Shell's `UpdateState`: check, download,
restart. It checks 15 seconds after launch, then every hour. By default a release it finds
waits for the user: the corner card offers Update, Details and Skip this version, and once
it is installed, "Restart now" (or About's "Restart to update") starts the new version.
With Settings → About → "Install updates automatically" on, the check installs what it
finds, and the app restarts into it once no Session works or waits for an answer and the
window is in the background, checking every minute.

MyGo's updater does the rest: it downloads the delta for the running version when there is
one (else the whole archive, as an app more than one version behind does), checks the
Ed25519 signature against the public key built into the app, and replaces the bundle. A file that is not signed with the key leaves the app as it
was. Development builds (`go run`) and `DROI_NO_UPDATE_CHECK=1` do not update.

## The signing key

`mygo.json`'s `updates.publicKey` is the public half of the key that signs updates. The secret
half is `mygo-update.key`, which `go tool mygo keygen` wrote to
`~/Library/Application Support/mygo/update-keys` on the computer that made it. It never goes
in the repository. Keep a copy in a password manager: installed apps take only updates signed
with it, so losing it means they no longer update. Give it to the workflow once:

```sh
gh secret set MYGO_UPDATER_PRIVATE_KEY < ~/Library/Application\ Support/mygo/update-keys/mygo-update.key
```

## The code signing certificate

The macOS app is signed with "Droi Code Signing", a self-signed certificate, not an Apple
Developer ID, so Gatekeeper still blocks it at first (the release notes say to run
`xattr -cr`). It is there so that macOS keeps what users grant Droi, such as Full Disk
Access, across updates: macOS remembers a grant by the app's designated requirement. Signed
ad hoc, that requirement is the hash of the build, so every version was a new app and lost
its grants; signed with the certificate it is `identifier "com.droi.app" and certificate
leaf = H"b4654063…"`, the same for every release.

The certificate, its private key and the password of the `.p12` are in
`~/Library/Application Support/mygo/signing` on the computer that made it
(`droi-code-signing.p12`, `droi-code-signing.password`). Keep a copy in a password manager:
a new certificate makes every installed Droi a new app again, and users grant it once more.
The workflow builds the macOS app on `ubuntu-24.04-arm` and signs it with `rcodesign`
(`apps/native/scripts/sign-macos.sh`), which MyGo runs as `macos.signCommand`. Give the
certificate and its password to the workflow once:

```sh
base64 -i ~/Library/Application\ Support/mygo/signing/droi-code-signing.p12 | gh secret set MACOS_CERTIFICATE
gh secret set MACOS_CERTIFICATE_PASSWORD < ~/Library/Application\ Support/mygo/signing/droi-code-signing.password
```

The workflow decodes them into `$RUNNER_TEMP/droi-macos.p12` and
`$RUNNER_TEMP/droi-macos.p12.password` (mode 600, removed by an `if: always()` step).
`sign-macos.sh` turns the `.p12` into a temporary combined PEM with `openssl pkcs12`
(trying `-legacy` too, so both OpenSSL 3 PBES2/AES-256 and legacy 3DES/SHA1 exports work),
in a private directory removed on exit; the password stays in the file, never on a command
line. It signs with the hardened runtime flag and the fixed designated requirement in
`apps/native/scripts/droi-macos.requirements`, so `codesign -d -r -` on the result is
identical to earlier releases. rcodesign 0.29.0 does not derive the same requirement for a
self-signed certificate on its own: it would write `certificate root = H"…"` instead of
`certificate leaf = H"…"`.

If the certificate ever changes, regenerate the requirement file on a Mac with `csreq` from
the new certificate's designated requirement, then commit it:

```sh
DR=$(codesign -d -r - /Applications/Droi.app | sed -n 's/^designated => //p')
csreq -r "=$DR" -b apps/native/scripts/droi-macos.requirements
csreq -r- -t < apps/native/scripts/droi-macos.requirements   # prints the same requirement
```

The disk image is made on Linux by `apps/native/scripts/build-dmg.sh`: `mkfs.hfsplus`
(hfsprogs) and `hfsplus addall --symlinks clone_link` fill an HFS+ image with the app, an
`Applications` link, `.DS_Store` (written by `scripts/gen-dsstore`, the same layout as
MyGo's) and `.VolumeIcon.icns`; `dmg build` from libdmg-hfsplus compresses it to LZMA UDIF
(`droi-<version>.dmg`), and `sign-macos.sh --dmg` signs it with the same certificate. The
Finder custom-icon flag on the volume itself is set only by MyGo on macOS, so the volume
icon file is present but Finder may show the default disk icon. The script also adds the
DMG's SHA-256 to the local `build/SHA256SUMS` when it runs on its own. The workflow builds
libdmg-hfsplus at the pinned commit `fa1f1561cad074f5bd75811d3914a4d6191679e1` and
downloads `rcodesign` 0.29.0 with its SHA-256 checked.

The platform build jobs run in parallel and each uploads only release assets with
`scripts/upload-release.sh` (raw build outputs and hidden files stay local, and
`SHA256SUMS` is not uploaded); the `publish` job runs `scripts/release-checksums.sh` once
all builds are done. It checks that the draft release has every expected asset and nothing
else, downloads them, writes the sorted `SHA256SUMS` of every asset except the manifests
and Relay's own files (matching earlier releases: DMG, archives, deltas, packages,
installers and install scripts) and uploads it before publishing. This keeps one writer of
`SHA256SUMS` and works the same when `build-native` runs on macOS.

To build the disk image on a Mac again, change `runs-on: ubuntu-24.04-arm` back to
`runs-on: macos-latest` in `.github/workflows/release.yml`: the Linux-only steps are
guarded by `if: runner.os == 'Linux'`, and the macOS keychain import step and MyGo's
`hdiutil` disk image run again (the macOS job signs the app with `codesign` through
`sign-macos.sh`'s local fallback, using `DROI_SIGN_IDENTITY`). The checksum step in
`publish` stays the same.

macOS turns a grant off as soon as another build with the same bundle identifier runs,
wherever it is, if that build does not meet the requirement. A local `mygo build` signs ad
hoc unless `DROI_SIGN_IDENTITY` names a certificate (or `macos.signingIdentity` is set):
`macos.signCommand` replaces `codesign` for the app, so `-sign` does not reach it (it still
signs the disk image on a Mac). Running that ad-hoc `Droi.app` turns Full Disk Access off
for the installed one, and it has to be granted again. `mygo dev` builds `com.droi.app.dev`,
and `go run` no bundle, so neither touches it.

## From the Electron app

The Electron Shell checks for `update-darwin-universal.json` in the latest Release before its
own `latest.json`. Once it is there, its update state is `native`: the About row and the
corner card say Droi is now a native app and link to the Release to download it. It installs
no more code updates of its own. The native app has the same bundle identifier and data
folder, so dropping it into `/Applications` over the old one keeps the Sessions, settings and
Pairing Token.

The first Release with the native app has no delta updates (no version is published before
it); the Electron users install it from the disk image, which the card links to.

## A release

1. Add the version's `## <version> - <date>` section at the top of `CHANGELOG.md` (Added,
   Changed, Fixed, in plain sentences). It becomes the release notes and the update's notes.
2. Run `scripts/release.sh <version>` on main. It bumps the version in the `mygo.json` and
   `devVersion` of `apps/native` and of the MyGo Phone App example `apps/native/phone`, which
   the identity tests keep equal, commits them with the changelog as `chore(release): <version>`, pushes main and the tag `v<version>`, and waits until the workflow has published the
   Release (about 6 minutes). Arguments after the version go to `git commit`, such as
   `--trailer "Co-authored-by: …"`.
3. Reinstall the Phone App with `pnpm install:phone`, so that it matches the release.

Push only `v<version>`: once the release is published, the workflow tags
`apps/native/v<version>` itself, the version other apps require of the Go module (ADR 0022),
and fails if that tag already exists. When a run fails only on a flaky test, fix the test on
main and rerun the failed jobs (`gh run rerun <id> --failed`) rather than releasing another
version.
To try a signed build locally:

```sh
MYGO_UPDATER_PRIVATE_KEY="$(cat ~/Library/Application\ Support/mygo/update-keys/mygo-update.key)" \
  go tool -modfile=apps/native/go.mod mygo build apps/native
```

The app signs ad hoc, as before; set `DROI_SIGN_IDENTITY="Droi Code Signing"` to sign with
the certificate instead (and remember that running an ad-hoc `Droi.app` resets its grants).
