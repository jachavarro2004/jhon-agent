# test/install — releases and the installers

Jhon is one public repository,
[jachavarro2004/jhon-agent](https://github.com/jachavarro2004/jhon-agent):
the source, the tests, the docs, the installers (`install.sh` and
`install.ps1` at the root) and the release workflow
(`.github/workflows/release.yml`) together. Every release is
built, signed and published there, from the tagged commit of the same
repository: no second repository and no deploy key.

The workflow's path matters: `jhon update` trusts signatures from
`https://github.com/jachavarro2004/jhon-agent/.github/workflows/release.yml@refs/tags/vX.Y.Z[-rc.N]`
(`IdentityPattern` in `engine/internal/distribution/update/verify.go`), the one signer it
trusts, and `install.sh` verifies the same identity. Moving or renaming the workflow, or changing its
identity check, needs the same change in both. Each of its jobs runs only
when `github.repository` is `jachavarro2004/jhon-agent`, so a tag pushed to a
fork or a private mirror builds nothing.

Signing needs no key: cosign keyless takes the workflow's GitHub OIDC token (`id-token: write`, granted to the build job only; publish alone gets `contents: write`).

## Releasing vX.Y.Z (or vX.Y.Z-rc.N)

1. The `## [X.Y.Z]` section of `CHANGELOG.md` is the release notes; commit it.
2. Tag the commit `vX.Y.Z` in jachavarro2004/jhon-agent and push the tag. The workflow checks the tag's form, checks out the tag, runs `jhon release pack` (which builds jhon and runs its Go tests) on amd64 and arm64, packs the commit again and requires the same bytes (`tools/release/repro.sh`), signs and verifies each core tarball and its SBOM and, on amd64, the shell's tarball and its SBOM, requires arm64's shell to be the same bytes as amd64's, and publishes the release; an `-rc.N` tag is published as a pre-release, so `jhon update` never offers it (test one with `JHON_RELEASES_URL`).

## Release assets

Five assets of the core per arch (amd64, arm64) and five of the shell, one
for both arches: fifteen in all:

| asset | what it is |
| --- | --- |
| `jhon-X.Y.Z-linux-<arch>.tar.gz` | the release's core: the source at the tag but `shell/`, and `build/jhon` |
| `jhon-X.Y.Z-linux-<arch>.tar.gz.sha256` | its checksum, for `sha256sum -c` |
| `jhon-X.Y.Z-linux-<arch>.tar.gz.sigstore.json` | its cosign keyless bundle |
| `jhon-X.Y.Z-linux-<arch>.spdx.json` | its SBOM, SPDX 2.3 JSON, written by `jhon release pack` (`engine/internal/distribution/release/sbom.go`) from the module list go embeds in the binary (go.mod and go.sum, replaces included) and the Go standard library |
| `jhon-X.Y.Z-linux-<arch>.spdx.json.sigstore.json` | the SBOM's cosign keyless bundle, the same identity as the tarball's |
| `jhon-shell-X.Y.Z.tar.gz` | the shell, jhon-shell (the folder `shell/`), the same for both arches |
| `jhon-shell-X.Y.Z.tar.gz.sha256` | its checksum, for `sha256sum -c` |
| `jhon-shell-X.Y.Z.tar.gz.sigstore.json` | its cosign keyless bundle, the same identity as the core's |
| `jhon-shell-X.Y.Z.spdx.json` | its SBOM, SPDX 2.3 JSON, written by `jhon release pack` from `shell/package-lock.json`'s packages that are not dev-only |
| `jhon-shell-X.Y.Z.spdx.json.sigstore.json` | the SBOM's cosign keyless bundle |

An SBOM needs no third-party tool or action: pack writes each, so it describes
exactly what its tarball holds (the core's, the binary; the shell's, its npm
packages) and is reproducible with it.

`jhon release pack` writes the shell's artifact beside the core's, the same
bytes on every arch: `jhon-shell-X.Y.Z.tar.gz` (the folder `shell/`, its
`package.json` and the root version entries of its `package-lock.json`
stamped X.Y.Z), its `.sha256`, and its SBOM `jhon-shell-X.Y.Z.spdx.json`
(`shell/package-lock.json`'s packages that are not dev-only, none today).
`jhon release install` makes it the release's `shell/` when it lies beside
the core, and refuses one that is a link or not a regular file (put the file
itself there), whose checksum or version does not match the core's, or that
another user than the core's owner owns (another user may
have put it there: remove it to install the core alone, or install the pair
from a folder of your own); a `.sha256` beside either artifact that is a
link, a FIFO, a directory, a file over 4 KiB or one that cannot be opened
is refused too; a refusal changes nothing. Over a release already there,
its shell and binary are replaced as one step: when one
replacement fails, the other is put back. `jhon release pack` refuses a
commit with no `shell/` folder before it builds, and packs nothing. The
workflow publishes the amd64 build's shell artifact; the arm64 build packs
it too and hands on only its sha256 sums, and the release is not created
unless the two are the same bytes.

The installers download only the core. `install.sh` checks a signature only
when cosign is installed, so it leaves the shell to the binary it installs:
with pi on, that binary's install step fetches `jhon-shell-X.Y.Z.tar.gz` of
its version and always checks its sha256 and its signature
(`prose/contracts/components.md`); `install.ps1` gets the same through
`install.sh`. When that fetch fails, jhon is installed and active with every
other runtime, and the step fails naming the artifact and why: run
`jhon setup` once the cause is fixed, and it fetches the shell. `jhon update`
downloads the shell beside the core and installs the pair, or nothing.

## Reproducible builds

The same commit packs to the same bytes. `jhon release pack` builds with
`CGO_ENABLED=0 go build -trimpath -buildvcs=false`, stamps the version, the
commit and the commit's date through `-ldflags -X` (never the clock), and
writes the tarball itself: entries sorted by name, every mtime the commit's
time, owner 0:0 with no user or group names, modes 0755/0644, GNU headers
with no PAX records, and a gzip header with no name or time. The bytes depend
on the Go toolchain too, which `setup-go` takes from `go.mod`. To check a
release locally, pack it, then run `tools/release/repro.sh build/jhon
<version> <out-dir>` in the same checkout; it compares each artifact, the
core and the shell, and each SBOM.

## CI cost

Every job of `release.yml` has a time limit, so no run can bill GitHub's
default 6 hours: check the tag 5 minutes, build 35 (rc1 took 14m24s on amd64 and
13m30s on arm64; that build also compiled a terminal multiplexer the release
no longer ships), publish 15. One run per tag; a
second push of the same tag waits rather than cancelling a release half-way.

The release runs in a public repository, where GitHub's standard hosted
runners are free ([GitHub Actions billing](https://docs.github.com/en/billing/managing-billing-for-your-products/managing-billing-for-github-actions/about-billing-for-github-actions)).
The `validate` workflow was disabled while the source was private and billed,
after hung runs reached the 6-hour limit and cost about 35 USD in a day. Its
file now caps every step and cancels a superseded run, but it stays disabled
until the owner turns it back on. It has a second job, `windows` (20
minutes): it builds, vets and tests the packages that compile for Windows
(the `PORTABLE` list, which `test/release` vets for `GOOS=windows`; the rest
of the module is Linux-only) and checks that `install.ps1` parses and fails
cleanly in PowerShell 7 and 5.1 on a runner with no WSL distro to install
into. install.ps1 has no local source, so no install runs there.

The installers' tests are `test/install/*.py`: `install.sh` runs in full, and
`install.ps1` is checked statically. Run them with
`python3 -I -m unittest discover -s test/install -p 'test_*.py'`.
