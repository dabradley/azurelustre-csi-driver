# Release Process

The Azure Lustre CSI driver is released on an as-needed basis. Production images
are built through [DALEC](https://github.com/Azure/dalec-build-defs) (the Azure
Container Upstream build system), which provides FIPS compliance, supply-chain
security, and publishing to the Microsoft Container Registry (MCR). Images not
built through DALEC cannot be released.

The CSI repository stores one version-neutral Helm chart source at
`charts/latest/azurelustre-csi-driver`. Released charts are immutable OCI
artifacts published to MCR by the clients Ev2 pipeline. The pipeline clones a
reviewed CSI commit, injects independently selected chart and driver image
versions into a temporary copy, validates every rendered image, packages the
chart, publishes it, and registers an AKS extension version equal to the chart
version.

## Version mapping

This document uses `vX.Y.Z` for the CSI driver release and `A.B.C` for the Helm
chart release. They are independent version axes:

| Surface | Example notation | Relationship |
| --- | --- | --- |
| CSI Git tag | `vX.Y.Z` | Pointer to repository commit for the release |
| Driver image family | `vX.Y.Z` | Derived from the CSI tag by DALEC |
| Driver image tags | `vX.Y.Z-<flavor>` | Append the target OS flavor to the image family |
| Helm chart version | `A.B.C` | Also the immutable OCI tag |
| AKS extension version | `A.B.C` | The clients pipeline uses the chart version for registration |
| Helm `appVersion` | `vX.Y.Z` | Informational metadata identifying the packaged driver release |
| Helm `image.tag` base | `vX.Y.Z` | The value that selects `vX.Y.Z-<flavor>` images |
| In-repo Helm chart | `version: 0.0.0`, `appVersion: latest`, `image.tag: latest` | Replaced only in Ev2's temporary copy |

The first published chart may use the same numeric value as the driver release,
but that is a choice, not an invariant. `A.B.C` is not necessarily derived from `X.Y.Z`.
Every chart change, including a change to `appVersion` or `image.tag`, requires
a new chart and extension version. A chart-only correction may therefore
advance `A.B.C` while continuing to deploy driver image family `vX.Y.Z`.

Steps 1 through 4 below release driver `vX.Y.Z`. Steps 5 and 6 independently
publish chart/extension `A.B.C` and select which driver image family it deploys.
Use `A.B.C` for chart steps and `vX.Y.Z` for driver steps.

## Branch and documentation model

`main` is the development branch. Its `latest-<flavor>` images and unversioned
`deploy/*.yaml` are for testing, not the default end-user install. The
[manifest installer](deploy/install-driver.sh) runs the selected release tag's
install script against that tag's manifests. Omitting the ref or passing
`main` selects the default release (`stable_release`).

| Branch | Code and image state | Documentation state |
| --- | --- | --- |
| `main` | All product, chart, and dependency PRs land here. `IMAGE_VERSION` and deploy images/labels use `latest`; the source chart stays version-neutral. | Product PRs update the `main (development only)` row and chart defaults. A publication PR updates the default install and release records in Step 7. |
| `release/vX.Y.Z` | Branch from a selected `main` commit, add the initial release snapshot, then append only needed fixes. RC and stable tags identify exact commits. | Identify the snapshot in the README and update its version examples. Keep release records and installer defaults as they were at the cut. Freeze the branch after the stable tag. |

Configure the repository accordingly:

- Protect `main`; require reviewed pull requests and prohibit force pushes.
- Restrict `release/v*` to release maintainers and prohibit force pushes.
  Add new commits for RC fixes without rewriting branch history.
- Protect `v*` tags from update and deletion. Allow only release maintainers to
  create them. This applies to both RC and stable tags.

Official DALEC release discovery is tag driven. A release-candidate tag such as
`vX.Y.Z-rc.1` creates or updates a separate prerelease spec PR, while a stable
tag such as `vX.Y.Z` creates the stable spec PR. Every generated spec pins the
tag's commit SHA and builds with `make azurelustre-dalec`. DALEC supplies the
tag-derived version as `IMAGE_VERSION`, overriding the Makefile's conditional
default.

DALEC accepts lightweight and annotated Git tags. Azure Lustre uses lightweight
release tags by repository convention.
The DALEC bot discovers upstream tags by polling `git ls-remote --tags` at
09:00 UTC Monday through Friday, or when its workflow is dispatched manually.
Pushing a CSI tag does not invoke DALEC synchronously, so wait for the next poll
or request a manual run when the spec PR is needed sooner.

Routine AKS qualification does **not** require a tag or spec PR. The Clients
pipeline uses the official DALEC recipes to build unsigned images from the
release branch. Create a tag only when you intend DALEC to publish an RC or
stable driver version. In either case the spec PR merge triggers the production
build, not the tag itself.

```text
main:    selected commit ----- reviewed fix ----- other work --> publication PR
              \
release:       initial snapshot ----- cherry-picked fix --> vX.Y.Z
                      |                        |
                untagged AKS test        untagged AKS test
```

Append reviewed fixes and test each new commit. Never move or delete a tag or
merge the release branch back to `main`. Work on `main` can continue during testing.

Before publishing v1.0.0, validate the
[0.x to 1.x migration](docs/install-csi-driver.md#migrate-from-0x-to-1x) on a
test cluster. Verify legacy teardown, clean installation, and reattachment of
a retained filesystem. An in-place upgrade from 0.x is not a supported path.

This document is the source of truth for the release surface. Any change that
adds, removes, or renames an image flavor, deploy manifest, chart file, install
path, or version-bearing document must update this checklist in the same pull
request. Verification covers known source files and behavior; it does not
discover every file that may need release-specific content.

## Step 1 - Create the release snapshot

### Select a commit from main

Merge the intended product work to `main`, then branch from the reviewed
commit. To select the current upstream tip:

```console
git fetch origin main
git switch -c release/vX.Y.Z origin/main
```

If `main` has moved past the intended cut, use the selected commit SHA instead
of `origin/main`. Later merges to `main` are not part of this release unless
deliberately incorporated as described in Step 3.

### Prepare the initial release snapshot

Prepare the initial release commit with the following changes:

- **Makefile**: set `IMAGE_VERSION ?= vX.Y.Z`.
- **Deploy manifests**: in every `deploy/*.yaml` containing the driver image,
  change `...:latest-<flavor>` to `...:vX.Y.Z-<flavor>`. Change every
  `app.kubernetes.io/version` label from `latest` to `vX.Y.Z`.
- **Version examples**: update driver image tags and DALEC version examples in
  `deploy/README-distribution-specific.md`, `docs/csi-debug.md`,
  `docs/csi-dev.md`, and `test/integration_dalec/README.md` for `vX.Y.Z`.
  Keep the documented Git/image tag and package/spec version formats, including
  the hyphen and tilde forms in prerelease examples.
- **README.md**: add this block after the **About** section, before the compatibility
  table. Replace `vX.Y.Z` with the snapshot version and `<DEFAULT_TAG>` with
  the value of `stable_release` in the snapshot's installer.

  ````markdown
  **This snapshot: `vX.Y.Z`.** Once the stable tag exists and its driver images
  are available in MCR, run this from the repository root to install this version:

  ```shell
  ./deploy/install-driver.sh vX.Y.Z
  ```

  With no argument or with `main`, this copy of the installer selects
  `<DEFAULT_TAG>`, not the snapshot. The `main (development only)` row below
  describes the development branch, not this checkout. After publication,
  see the [GitHub Release notes](https://github.com/kubernetes-sigs/azurelustre-csi-driver/releases/tag/vX.Y.Z)
  for the matching Helm chart version.
  ````

The snapshot commit changes only the Makefile, deploy manifests, and
documentation listed above. Its source chart, published release tables,
recommended chart version, and `stable_release` are inherited from the
selected `main` commit. Do not claim that the images or chart are available
yet. Use Step 2 for branch validation and Step 7 to record what shipped.

### Audit the release surface

Before committing, review the complete working-tree diff against the selected
`main` commit (`HEAD` at this point); do not review only the files named
above.

Search every current release-bearing area for the previous stable version and
for `latest`. Review each result rather than expecting no matches
(`<PREVIOUS>` should match the most recent released version):

```console
git grep -n -E 'v<PREVIOUS>|latest' -- Makefile deploy charts README.md docs \
  test/integration_dalec/README.md
```

Confirm that:

- Every flavor from `make print-all-flavors` has the intended versioned deploy
  image and label.
- The README snapshot version, explicit install argument, and release-notes
  link match the version in the deploy manifests. Its no-argument default
  matches the installer pin, not the snapshot version.
- The `main (development only)` row in `README.md` agrees with the selected
  `values.yaml`, including every flavor and Lustre client version.
- The `Chart configuration` defaults in `charts/README.md` agree with the
  selected `values.yaml`, including each Lustre client version and SHA suffix.
- The source chart remains `0.0.0` / `latest` / `latest`.
- There is no `charts/index.yaml`, committed chart archive, or versioned chart
  directory.
- `stable_release` is unchanged from the selected `main` commit. The candidate
  must not become the default release.
- Every changed or newly added release-sensitive file is represented in this
  checklist.

`make verify` checks the known deploy/chart mapping, source-chart layout,
scripts, and source quality. A successful verification run does not prove that
every README, install path, or newly introduced release surface was updated.
The full diff and search above remain required.

Commit and push the snapshot. Include only files that actually changed:

```console
git add <...>
git commit -m "Prepare vX.Y.Z release snapshot"
git push -u origin release/vX.Y.Z
```

Wait for the release-branch GitHub checks to pass on the pushed commit.

## Step 2 - Test the release branch on AKS without a tag

Queue the Clients **CSI integration** pipeline with these settings:

| Parameter | Value |
| --- | --- |
| `buildDalecCandidate` | `true` |
| `csiRepo` / `csiRef` | Default upstream repository / `release/vX.Y.Z` |
| `csiImageRepositoryOverride` / `csiImageTagOverride` | `none` / `none` |
| `clusterCoverage` / `skipInfra` | `standard` / `false` |
| `deploymentMode` / `extensionInstallMethod` | `all` / `chart-validation` |
| `csiChartVersion` / OS SKUs | `latest` / Ubuntu 22.04, Ubuntu 24.04, Azure Linux 3 |

The pipeline pins the CSI source and the DALEC definitions to exact commits,
builds `azcu` from that definitions checkout, generates and validates the
three specs, and builds unsigned images. It verifies all four platform
manifests (Jammy amd64, Noble amd64 and arm64, Azure Linux 3 amd64) before
pushing the images to a run-specific repository in the conformance ACR.
**The registry allows anonymous pulls.** Do not include confidential content
in candidate images.

The deployment manifests, chart, and Go tests come from the same CSI commit.
You do not need to create a DALEC PR, copy GitHub artifacts, or publish to MCR.

Record the passing pipeline run, the two SHAs and image digests from its
`dalec-candidate-<attempt>` artifact, and the OS/architecture actually
exercised on AKS. Verify static mounts, dynamic provisioning and chart
installation. An arm64 build alone is not an arm64 mount test. This is a
functional test, not qualification of production signing or a published extension.

## Step 3 - How to incorporate a release-candidate fix

Skip this step when the candidate passes unchanged.

Review and merge product fixes to `main` first. Cherry-pick only the reviewed
fix commits onto the existing tip of `release/vX.Y.Z`. Do not merge `main`
into the release branch or cherry-pick the PR merge commit. Commit corrections
that affect only the release snapshot directly on the release branch.

When resolving conflicts, keep the product fix and the `vX.Y.Z` release
metadata in the Makefile, deploy manifests, and snapshot documentation. Keep
the source chart version-neutral and do not add prospective release records.

Push without force, wait for branch checks, and repeat Step 2 for the new
commit. No RC tag is required. Never reuse a passing result from an older SHA.

## Step 4 - Build and publish the stable images

### Choose whether to publish a signed RC

For routine releases, proceed directly to `vX.Y.Z`. If the signed-image test
must pass **before the stable image becomes publicly pullable**, publish
`vX.Y.Z-rc.N` first. This is useful for the first release through a new
build process or after a major packaging change. In this case merging the
RC spec PR and publishing the RC to MCR are intentional.

### Tag the tested SHA, review the spec PR, and test MCR

1. Confirm that the release-branch tip still equals the **CSI commit** from the
   passing Step 2 run. If it changed, repeat Step 2. Tag that SHA, not a
   moving branch. Substitute the chosen RC or stable tag and the full tested SHA:

   ```console
   git tag <TAG> <TESTED_CSI_SHA>
   git push origin refs/tags/<TAG>
   ```

2. Wait for DALEC to open the matching spec PR (or request a manual upstream
   trigger). Review all three generated specs: verify the pinned CSI SHA,
   build inputs, container targets, and platforms against the recorded DALEC
   definitions and candidate. Account for the intended RC/stable version
   difference: DALEC uses `~rc.N` in package versions, and `-rc.N` in Git and
   image tags. If packaging changed materially, retest before merging. Use
   the [hosted PR image procedure](docs/test-dalec-pr-images.md) only when
   you need to test the exact PR build.
3. Once official CI passes, approve and merge the spec PR for the version
   you intend to publish. Production **rebuilds and signs** it; it does not
   promote the unsigned candidate or PR artifact.
4. When all MCR flavors are available, run the full Step 2 AKS matrix again.
   Set `buildDalecCandidate=false`, `csiRef=<TAG>`,
   `csiImageTagOverride=<TAG>`, and
   `csiImageRepositoryOverride=mcr.microsoft.com/oss/v2/kubernetes-csi/azurelustre-csi`.
   Record the tested MCR digests and results. Do not assume candidate and
   production digests match.
5. If you tested a signed RC successfully, repeat steps 1–4 for the **separate
   stable tag and spec PR** on that same commit. A successful RC is not a
   test of the stable rebuild. If an RC needs a fix, return to Step 3 and
   use a new RC number. Never move an existing tag.

Do not publish the chart, promote the extension, or advance the installer
default until the **stable MCR images** pass. A failed stable qualification
does not retract already-public images: stop promotion and cut a corrected
version. Freeze `release/vX.Y.Z` at the stable tagged commit.

## Step 5 - Publish the chart and validate the preview extension

The extension chart may be published only after every required driver flavor is
available in MCR. In `Avere-laaso-clients`, open a reviewed PR:

- Select a new, unused chart version `A.B.C`. This is also the AKS extension
  version; it is not derived from driver version `vX.Y.Z`.
- In `pipelines/extension/chart-source.yml`, set `chartGitRef` to the full
  commit SHA referenced by the stable `vX.Y.Z` tag. Do not use a branch or
  moving tag.
- In `pipelines/extension/ev2_extension_version_rollout.yml`, set the
  `driverImageVersion` default to `vX.Y.Z`.
- Review the pinned chart source and every enabled image flavor.

Resolve the tag's commit SHA with:

```console
git rev-parse 'vX.Y.Z^{}'
```

After that PR merges, run the extension pipeline with:

| Parameter | Value |
| --- | --- |
| `extensionVersion` | `A.B.C` |
| `driverImageVersion` | `vX.Y.Z` |
| `includeAzureLinux3` | `true` |
| `publishOnly` | `false` |
| `releaseTrain` | `preview` |
| `isCustomerHidden` | `true` |
| `rolloutType` | `normal` |

The pipeline must complete these gates in order:

1. Clone the chart from the reviewed CSI commit.
2. Set chart `version` to `A.B.C`; independently set `appVersion` and
  `image.tag` to driver image family `vX.Y.Z`.
3. Render the chart and verify every workload image resolves from MCR.
4. Publish the immutable OCI chart to the team ACR; the MCROnboard webhook then
  syndicates it to
  `mcr.microsoft.com/microsoft.azuremanagedlustre/azurelustre-csi-driver:A.B.C`.
5. Wait until the public MCR digest exactly matches the ACR digest.
6. Register extension version `A.B.C` on the preview train with
  `isCustomerHidden=true`.

Record the pipeline run and published chart digest. Validate the preview
extension on supported AKS versions and node OS SKUs. Cover
installation, static mounts, dynamic provisioning, extension reconciliation,
uninstall, and clean reinstall. Include upgrade validation when a healthy prior
extension version exists.

Published chart tags are immutable. If preview validation finds that chart
content must change, review the chart fix on `main` and select a new chart
and extension version. Pin `chartGitRef` to an exact commit containing only
the intended chart changes relative to the validated source. If necessary,
backport the reviewed fix onto that source on a separate chart-fix branch;
do not move the frozen driver branch or tag. Retain `driverImageVersion=vX.Y.Z`
when the driver images are unchanged.

## Step 6 - Promote the extension version to stable

After the preview extension passes validation, rerun the same clients
pipeline with the same `chartGitRef`, chart/extension version `A.B.C`,
driver image version `vX.Y.Z`, and flavor set. Change only:

| Parameter | Value |
| --- | --- |
| `releaseTrain` | `stable` |
| `isCustomerHidden` | `false` |

The pipeline verifies that the existing OCI chart has identical extracted
content and reuses its digest. It must not publish different content under the
same version. Confirm the extension version is available on the stable train
before recommending it in the published chart records.

## Step 7 - Record the release on main

Open one publication PR from the current `main` after validating the published
driver images and promoting the chart. The reviewed product fixes are already
on `main`; do not merge the release branch, cherry-pick its snapshot, or
restore tagged deploy YAML onto `main`.

```console
git fetch origin main --tags
git switch -c publish-vX.Y.Z origin/main
```

- After verifying that every driver image flavor for `vX.Y.Z` is available in
  MCR, set `stable_release` in `deploy/install-driver.sh` to `vX.Y.Z`. Never
  use an RC as the default release.
- In `README.md`, add the release row from the tagged manifests and chart
  configuration. Move the `default script install` label to that row; retain
  historical rows and the `main (development only)` row. Do not copy the
  release snapshot's `This snapshot` block to `main`.
- Record the promoted chart `A.B.C` and its actual driver family in
  `charts/README.md`. Set the recommended `CHART_VERSION` in that guide and
  `docs/install-csi-driver.md` to the promoted version.
- Update the released image and DALEC examples listed in Step 1 without
  overwriting newer source or documentation from `main`.

Run `make quicklustre verify sanity-test-local` and review the PR diff against
`main`. It should change only the install pin and release records/examples.
The Makefile, unversioned deploy images/labels, and chart source stay in
their development configuration. The release branch and tags remain unchanged.

### Create the GitHub release

After the `main` PR merges, cut the
[GitHub Release](https://github.com/kubernetes-sigs/azurelustre-csi-driver/releases)
on the driver tag. Readers of the tagged README use these notes to find the
matching promoted Helm chart. Identify the chart version and the driver image
family it deploys. Use the actual versions in the example below.
`charts/README.md` remains the authoritative chart-to-driver mapping because
chart-only releases do not create driver tags.

```console
gh release create vX.Y.Z --verify-tag --title "vX.Y.Z" \
  --notes "Helm chart A.B.C deploys driver image family vX.Y.Z." \
  --generate-notes
```

## Chart-only releases

A chart release does not require a new driver release. When reviewed chart
source changes while driver image family `vX.Y.Z` remains valid:

1. Review the chart fix on `main` and select the exact chart-source commit
   as in Step 5.
2. Choose a new chart/extension version `A.B.C`; do not create a CSI `vX.Y.Z`
  tag, DALEC spec, or driver image.
3. In `pipelines/extension/chart-source.yml`, pin `chartGitRef` to the selected
   chart-source commit. Keep `driverImageVersion=vX.Y.Z` in the rollout pipeline.
4. Validate the preview extension, then promote it to stable (Steps 5 and 6).
5. In one publication PR to `main`, record the chart-to-driver mapping and
   recommended chart version as in Step 7. Leave the installer pin, driver
   tags, images, and unversioned deploy manifests unchanged.

The previous chart version remains immutable and available. Advancing `A.B.C`
does not change the driver version reported by `appVersion` or selected by
`image.tag` unless the chart release deliberately chooses another published
driver image family.

Prepare any version-specific changes to the
[Microsoft Learn CSI driver docs](https://learn.microsoft.com/azure/aks/azure-managed-lustre-overview)
during release validation. Their source is in
[azure-aks-docs-pr](https://github.com/MicrosoftDocs/azure-aks-docs-pr)
under `articles/aks/azure-managed-lustre-*.md`. Keep installation, upgrade,
uninstall, image-security examples, and provisioning references consistent with
the released chart and driver. Preserve historical compatibility rows.
Coordinate legacy AMLFS-page redirects and navigation in
[azure-stack-docs-pr](https://github.com/MicrosoftDocs/azure-stack-docs-pr);
do not maintain a second copy of the CSI procedures there.
Publish those changes in coordination with the stable extension and `main`
update; do not leave them as a post-release cleanup task.
