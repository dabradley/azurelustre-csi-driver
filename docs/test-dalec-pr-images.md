# Troubleshooting a hosted DALEC image build

Use this only to investigate a DALEC-hosted build or to test a packaging
change specific to a spec PR. For normal release-branch qualification, use
[the automated candidate build](../RELEASE.md#step-2---test-the-release-branch-on-aks-without-a-tag).
If a prerelease PR exists only for diagnosis, convert it to **Draft**, verify
the badge, apply `do-not-merge/hold`, and comment **"Validation only; do not
mark ready, approve, queue, or merge."** Remove it from the queue and disable
auto-merge if necessary. `azcu-bot/hold` prevents overwrites, not merges.
Keep it in Draft until superseded; closing an active RC PR can cause the next
tag scan to open a new one.

The conformance ACR allows anonymous pulls. Only copy images whose contents
can be shared publicly.

On the spec PR, open **Checks → CI Build → Summary → Artifacts** for the
current PR head. Use the run ID from `/actions/runs/<RUN_ID>`, not the
displayed build number. The `_image_` entries are the actual OCI images;
`_sbom_` and `_provenance_` are not. Sign in with `gh` (Actions read access)
and `az` (conformance ACR push access). The following Bash block requires
Docker for `az acr login`, [azcu](https://github.com/Azure/dalec-build-defs#developing-azcu),
[ORAS CLI](https://oras.land/docs/installation/), `jq`, and `tar`:

```bash
(
  set -euo pipefail
  read -rp 'DALEC spec PR number: ' pr
  read -rp 'CI Build run ID: ' run
  read -rp 'Exact CSI Git tag (including v and any -rc.N): ' tag
  source_repo=Azure/dalec-build-defs
  head=$(gh pr view "$pr" -R "$source_repo" --json headRefOid --jq .headRefOid)
  attempt=$(gh run view "$run" -R "$source_repo" --json workflowName,event,status,headSha,jobs,attempt |
    jq -er --arg head "$head" 'select(.workflowName == "CI Build" and .event == "pull_request"
      and .status == "completed" and .headSha == $head
      and any(.jobs[]; .name == "build-success" and .conclusion == "success")) | .attempt') ||
    { echo "Not a passing CI Build for the current spec PR head ($head)." >&2; exit 1; }

  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  cd "$work"
  pattern="*_image_kubernetes-csi_azurelustre-csi_linux-*_${tag}"
  gh run download "$run" -R "$source_repo" --dir images \
    -p "$pattern-jammy-[0-9]*" -p "$pattern-noble-[0-9]*" -p "$pattern-azurelinux3-[0-9]*"
  for image in images/*; do
    tar -xf "$image/${image##*/}.tar" -C "$image"
  done

  acr=amlfsconformanceacr
  registry=$(az acr show --name "$acr" --query loginServer --output tsv)
  prefix="dalec-ci/$run-$attempt"
  repository="$registry/$prefix/kubernetes-csi/azurelustre-csi"
  azcu index create --layouts images --out indexes --registry "$registry" --prefix "$prefix"

  # Verify the platforms inside each image index before pushing anything.
  jq -r '.indexes[] | [.layout, .tag] | @tsv' indexes/images.json > copies
  while IFS=$'\t' read -r layout revision_tag; do
    flavor=${revision_tag#"$tag"-}
    oras manifest fetch --oci-layout "$layout:$revision_tag" |
      jq -er --arg flavor "${flavor%-*}" '[$flavor] + ([.manifests[].platform |
        select(.os == "linux") | .os + "/" + .architecture] | sort) | join(" ")'
  done < copies | LC_ALL=C sort > platforms
  diff -u <(printf '%s\n' 'azurelinux3 linux/amd64' 'jammy linux/amd64' 'noble linux/amd64 linux/arm64') platforms

  az acr login --name "$acr"
  while IFS=$'\t' read -r layout revision_tag; do
    image="$repository:${revision_tag%-*}"
    expected=$(oras resolve --oci-layout "$layout:$revision_tag")
    oras cp --from-oci-layout "$layout:$revision_tag" "$image"
    actual=$(oras resolve "$image")
    [[ "$actual" == "$expected" ]] || { echo "$image: expected $expected, got $actual" >&2; exit 1; }
    printf '%s@%s\n' "$image" "$actual"
  done < copies
  printf 'DALEC PR head: %s\ncsiRef: %s\ncsiImageRepositoryOverride: %s\ncsiImageTagOverride: %s\n' \
    "$head" "$tag" "$repository" "$tag"
)
```

Run the Standard qualification matrix with `buildDalecCandidate=false` and
the three printed parameters. Record the run URL, head SHA, image digests and
results. If the DALEC PR head changes, use the new CI Build run.
