# Maintaining verification tools

Run these commands from the repository root in Bash. Metadata queries use
`curl`, `jq`, and authenticated `gh`. Choose reviewed releases, not `latest`.

## Pins and ownership

| Tool | Pin location | Update together |
| --- | --- | --- |
| Helm | [ensure-helm.sh](../hack/ensure-helm.sh) | `HELM_VERSION`, both architecture hashes |
| yq | [ensure-yq.sh](../hack/ensure-yq.sh) | `YQ_VERSION`, both architecture hashes |
| golangci-lint | [ensure-golangci-lint.sh](../hack/ensure-golangci-lint.sh) | `GOLANGCI_LINT_VERSION`, both architecture hashes |
| ShellCheck | [verify-shellcheck.sh](../hack/verify-shellcheck.sh) | `SHELLCHECK_VERSION` without `v`, both hashes |
| codespell | [verify-codespell.sh](../hack/verify-codespell.sh) | Version, wheel URL, wheel hash |
| yamllint | [requirements](../hack/tools/yamllint-requirements.txt), [verifier](../hack/verify-yamllint.sh) | Complete dependency lock, `YAMLLINT_VERSION` |
| markdownlint | [package.json](../hack/tools/markdownlint/package.json), [package-lock.json](../hack/tools/markdownlint/package-lock.json) | Exact `markdownlint-cli` dependency, complete npm lock, Node.js requirements |
| misspell | [ensure-misspell.sh](../hack/ensure-misspell.sh) | `MISSPELL_VERSION`, including `v` |
| Trivy (driver images) | [trivy.yaml](../.github/workflows/trivy.yaml) | `TRIVY_VERSION` for all three blocking image scans |
| Trivy (verification tools) | [dev-tool-security.yaml](../.github/workflows/dev-tool-security.yaml) | Advisory scanner version and Linux amd64 release archive SHA-256 |

For Helm, yq, golangci-lint and misspell, the verifiers and the binary scan
call the same `ensure-*` helper. It installs or reuses the pinned executable
and prints its absolute path on stdout. The [Go lint workflow](../.github/workflows/static.yaml)
uses `ensure-golangci-lint.sh --tool-version` to read the pin without installing.
Codespell's workflow runs its local verifier. Do not duplicate pins. Action
commit SHAs pin the action, not necessarily its tool.
[Dependabot](../.github/dependabot.yml) checks Actions, Go modules and the
markdownlint CLI. Shell constants and the Python lock need separate maintenance.

## Development tool vulnerability report

The [Development tool security workflow](../.github/workflows/dev-tool-security.yaml)
compares the repository-selected verification tools with Trivy's vulnerability
database. Locked installs and Dependabot version updates are not vulnerability
checks. The report runs only in GitHub Actions. It does not install a scanner
on developer machines, run as part of `make verify`, or change the three
blocking driver image scans.

| Actions job | What gets checked |
| --- | --- |
| `packages` | `trivy fs` reads the complete Markdownlint npm lock (including dev dependencies), the hashed yamllint requirements, and a requirement derived from the codespell verifier's wheel pin. It does not install npm or Python packages. |
| `binaries` | `trivy rootfs` reads the actual Helm, yq, golangci-lint and misspell executables selected by the normal installers. This includes their embedded Go modules and standard libraries, which a source lockfile scan would miss. |

Both jobs run on PRs into `main` and `development`, pushes to those branches
and `release/**`, and manual dispatch. The weekly schedule runs on the default
branch once the workflow is present there, so new advisories don't need a PR to
be discovered. In the **Actions run summary**:

- **No known findings** means the expected packages or binaries were inventoried
  and Trivy reported no matching advisories.
- **Findings** produce a warning, not a failed check. The summary shows Trivy's
  findings table (up to 800 KB), including installed and fixed versions. Download the
  `dev-tool-packages` or `dev-tool-binaries` JSON artifact for every finding.
  All severities and findings without fixes are included.
- **Incomplete** is a failed check, not a clean result. Inspect the failed step
  for input, scanner/database, inventory or upload errors. The other job can
  still finish. Leave these jobs out of required branch checks while advisory.

To request a fresh check, open **Development tool security** in the **Actions**
tab and select **Run workflow**.
The workflow runs Trivy directly: exit `10` means findings; any other nonzero
scan status is an error. Exit `0` alone is not proof of coverage. The workflow
checks the locked package versions and each binary's main module and Go standard
library against Trivy's inventory before it reports a clean result.

### Coverage limits and remediation

CI checks the shared pins on Linux amd64, not every developer's machine.
Different architectures or a misspell executable cached from an older Go
compiler can have different findings. The report is a package-version match,
not proof that the affected code runs. It does not cover ShellCheck's compiled
Haskell dependencies, system libraries, host toolchains or package managers, the scanner itself, or code
bundled in Actions. Release checksums verify identity, not absence of vulnerabilities.

The reporting baseline (2026-12-17) keeps the existing pins. Known follow-ups
remain visible; none are suppressed:

- **Markdownlint:** [GHSA-238p-pmpm-9mq7](https://github.com/advisories/GHSA-238p-pmpm-9mq7)
  affects KaTeX 0.16.47. The first fixed release (0.18.2) is outside the
  `^0.16.0` range accepted by `micromark-extension-math` 3.1.0. Recheck when
  the upstream chain changes; don't force an incompatible override or CLI downgrade.
- **Helm and yq:** The existing releases embed affected Go dependencies. Review
  Helm 3.22.2 and yq 4.55.1 separately with both architecture hashes and the
  chart and uninstall checks. A newer Helm release can still have findings.
- **golangci-lint:** The 2.16.0 upgrade trial exposed four blocking lint
  diagnostics: an unchecked channel result, two directory modes, and a test
  credential file in a shared temporary directory. Triage them before adopting
  the release; don't disable the rules to pass verification.
- **misspell:** An existing binary retains the standard library it was built
  with. For findings in that library, select a patched, supported Go compiler
  and rebuild the cached executable rather than changing the misspell module pin.

For each remediation, review the upstream release and compatibility, preserve
the lockfiles and integrity checks, run the affected advisory job again, and
finish with [the normal upgrade validation](#validate-an-update). If a fix must
wait, document the affected pin, reason and condition for revisiting it here.

## Native releases

Use the script's download URL to identify the exact Linux amd64 and arm64
artifacts. Hash the downloaded archive or binary, not an extracted file.

| Tool | Repository | Artifact names |
| --- | --- | --- |
| yq | `mikefarah/yq` | `yq_linux_amd64`, `yq_linux_arm64` |
| golangci-lint | `golangci/golangci-lint` | `golangci-lint-<version>-linux-<arch>.tar.gz` |
| ShellCheck | `koalaman/shellcheck` | `shellcheck-v<version>.linux.x86_64.tar.xz`, `shellcheck-v<version>.linux.aarch64.tar.xz` |

List the release's published asset digests and URLs, substituting the selected
repository and tag:

```bash
repository=mikefarah/yq
tag=v4.53.3
gh api "repos/${repository}/releases/tags/${tag}" --jq \
  '.assets[] | [.name, .digest, .browser_download_url] | @tsv'
```

Helm publishes checksum sidecars instead:

```bash
version=v3.21.0
for arch in amd64 arm64; do
  curl --fail --silent --show-error \
    "https://get.helm.sh/helm-${version}-linux-${arch}.tar.gz.sha256sum"
done
```

Before updating constants, download both selected artifacts with
`hack/tools/download-verified.sh <url> <sha256> <temporary-file>`, using the
published digest without its `sha256:` prefix. Remove temporary downloads
afterward. Missing or mismatched digests require investigation or an upstream
checksum manifest; do not substitute the hash of an unexplained download.
Update the version and both hashes in the same change.

## Python wheels

Inspect the selected release's Python requirement and runtime dependencies.
This example prints a complete hashed requirement entry for non-yanked
universal wheels and Linux x86_64/arm64 wheels:

```bash
package=PyYAML
version=6.0.3
release=$(curl --fail --silent --show-error \
  "https://pypi.org/pypi/${package}/${version}/json")
printf '%s\n' "${release}" | jq '.info | {requires_python, requires_dist}'
printf '%s\n' "${release}" | jq -r '
  [.urls[]
    | select(.packagetype == "bdist_wheel" and .yanked == false)
    | select(.filename | test("-none-any\\.whl$|(manylinux|musllinux).*_(x86_64|aarch64)\\.whl$"))
    | .digests.sha256] as $hashes
  | if ($hashes | length) == 0 then error("No supported wheels found")
    else (["\(.info.name)==\(.info.version)"] +
      ($hashes | map("    --hash=sha256:" + .))) | join(" \\\n") end'
```

For yamllint, replace each changed package's entire entry in the requirements
file. Review dependencies recursively, ignoring extras not enabled, and pin
and hash every runtime dependency. Retain wheels for both architectures and
supported Python versions, not just the local interpreter. A yamllint version
change also needs `YAMLLINT_VERSION` updated in its verifier. The cache includes
the lock digest and Python ABI, so no manual cache deletion is needed.

For codespell, set `package=codespell` and the selected version, fetch its
release JSON as above, then obtain the universal wheel URL and hash:

```bash
printf '%s\n' "${release}" | jq -er '
  [.urls[] | select(.packagetype == "bdist_wheel" and .yanked == false)
    | select(.filename | endswith("-py3-none-any.whl"))]
  | if length == 1 then .[0] | [.url, .digests.sha256] | @tsv
    else error("Expected one universal Python 3 wheel") end'
```

Update its version, URL, and hash together. If a future codespell release adds
runtime dependencies, lock those too. Verify a deliberate file-based spelling
error returns nonzero and its output still matches the file/line/message
groups in [codespell-problem-matcher.json](../.github/codespell-problem-matcher.json).

## Updating markdownlint

Update `markdownlint-cli`, not the `markdownlint` library it depends on.
[verify-markdownlint.sh](../hack/verify-markdownlint.sh) reads the exact CLI
version from the [private npm project](../hack/tools/markdownlint/package.json).
Do not edit the script, install a global CLI or update files under `_output`.

Choose a [reviewed release](https://github.com/igorshubovych/markdownlint-cli/releases).
Replace `0.50.1` in both examples with that version. Check the release notes,
Node.js requirements and dependencies first:

```bash
node --version && npm --version &&
  npm view markdownlint-cli@0.50.1 version engines dependencies --json
```

**To upgrade the CLI**, update the exact pin and regenerate the lock together:

```bash
npm --prefix hack/tools/markdownlint install --save-exact --package-lock-only \
  --engine-strict --ignore-scripts --no-audit --no-fund markdownlint-cli@0.50.1
```

**To refresh transitive dependencies without changing the CLI**, use this
instead. Routine npm version PRs target the direct dependency, so do not rely
on them to refresh every indirect package.

```bash
npm --prefix hack/tools/markdownlint update --package-lock-only \
  --engine-strict --ignore-scripts --no-audit --no-fund
```

Review the changed versions, registry URLs and integrity hashes. Check the
resolved tree and lint the repository:

```bash
npm --prefix hack/tools/markdownlint ls --package-lock-only --all &&
  hack/verify-markdownlint.sh
```

Commit the changed npm files together. The verifier copies them into a cache
keyed by CLI version, a digest of both files and the exact Node.js version.
It runs `npm ci` with engine checks enabled and install scripts disabled.
A lock-only change therefore takes effect without deleting the old cache.

Transitive packages can require a newer Node.js release than the CLI declares.
Check the supported versions in [the development guide](csi-dev.md) and
[validate the update](#validate-an-update) on each supported release line.
If a runtime change is needed, update `engines.node`, the development guide,
the Linux workflow and the validation versions below together.

## Other packages and runtimes

```bash
go list -m -mod=mod -json github.com/client9/misspell@v0.3.4
```

Review release notes and Go toolchain compatibility for misspell/golangci-lint.
For Trivy, check compatibility with the selected action revision and validate
all three configured image scans; `make verify` does not run those scans.

When raising the Python minimum, update [ensure-python.sh](../hack/ensure-python.sh),
the [dev prerequisites](csi-dev.md), and the validation versions below together.
The [Linux workflow](../.github/workflows/linux.yaml) selects Python 3.12;
ensure CI meets the new minimum. CI and local minimum versions need not be identical.

## Validate an update

Run the affected verifier on valid input and on a deliberate error in an
isolated copy; require success and failure respectively. Also check cold
installation, a damaged cached executable, and warm reuse without its package
manager or downloader. Do not modify the real source tree or delete its cache
to make these tests. Finish with `make quicklustre verify sanity-test-local`.

For Python tools, this Linux Docker example checks installation and offline
reuse on the minimum and CI runtimes. Containers are removed automatically;
record existing images with `docker image ls` first and afterward remove only
newly pulled test images with `docker image rm <image>`.

```bash
for image in python:3.8.20-slim-bookworm python:3.12-slim-bookworm; do
  docker run --rm -i --mount "type=bind,src=$PWD,dst=/src,readonly" \
    --tmpfs /src/_output:exec --workdir /src "${image}" bash -s <<'BASH'
set -euo pipefail
apt-get update -qq
apt-get install -qq --no-install-recommends git curl ca-certificates
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0=/src
hack/verify-yamllint.sh
hack/verify-codespell.sh
python3 -m pip uninstall --yes pip
PIP_NO_INDEX=1 hack/verify-yamllint.sh
PIP_NO_INDEX=1 hack/verify-codespell.sh
hack/verify-boilerplate.sh
BASH
done
```

Check foreign-platform wheel availability and hashes inside the same Python
container, before removing pip:

```bash
for version in 3.8 3.12; do
  for arch in x86_64 aarch64; do
    python3 -m pip download --disable-pip-version-check \
      --require-hashes --only-binary=:all: \
      --platform "manylinux2014_${arch}" --python-version "${version}" \
      --implementation cp --abi "cp${version//./}" \
      --dest "/tmp/wheels/${version}/${arch}" \
      --requirement hack/tools/yamllint-requirements.txt
  done
done
```

Cross-downloading is not native ARM64 execution coverage. Run the affected
verifiers on an ARM64 host before claiming that coverage. For Markdown checks,
use `node:22.22.2-bookworm-slim`, `node:24.15.0-bookworm-slim` and
`node:26.0.0-bookworm-slim` with the same mounts. Install `git` and
`ca-certificates` and run `hack/verify-markdownlint.sh` twice, removing npm
from `PATH` before the warm run. For native-tool checks also install `curl`
and `xz-utils`. Helm chart verification also
requires `make`; misspell and golangci-lint require a compatible Go compiler,
which the Node image does not provide. Follow the
[Go version guidance](csi-dev.md#clone-repo-and-build-locally). Run the corresponding
native verifiers twice, disabling downloads before the warm run.
