# Upgrade the Azure Lustre CSI driver on AKS

Read the target release's migration instructions before changing the driver.
Use the method that owns the existing installation, with the same namespace
and CSI driver name:

- **Manifest installation:** follow [Upgrade in place](./install-csi-driver.md#install-with-kubectl).
- **Bare Helm:** follow [Upgrade](../charts/README.md#upgrade).
- **AKS extension:** use the [extension update modes](../charts/README.md#aks-extension-update-modes).
  Do not upgrade an extension-managed installation with Helm.

## What happens to mounts?

**Compatible releases:** When both versions support idle client upgrades
(after v0.7.0), the node pods roll normally. A busy node keeps serving
existing **and new** mounts with its loaded Lustre client. If the replacement
kernel package is missing but the userspace tools install and the resident
client is healthy, keep workloads running: the loader retries the package
without blocking mounts. It switches when it observes the target is prepared
and the client is idle after the last unmount and local cleanup. A cold node with no loaded client still
needs the kernel package to mount. A permanent mount can keep the old build
running indefinitely.
For an urgent fix, [check the reason on each node](./csi-debug.md#check-loaded-client-versions)
first. Moving workloads can help a node waiting for the last mount; it cannot
make a missing package available.
A completed rollout is not proof the fix is active.

**Incompatible mount state:** At startup the loader checks
`/run/azurelustre-csi/mount-state-generation`. This number identifies which
driver can use **and clean up** the live mounts; it is not the Lustre build or
chart version. A matching generation allows a busy node to start normally.
If the generation is missing or different, the loader must first confirm the
client is idle. Otherwise the new node driver and registrar do not start,
even if the loaded kernel module is exactly the requested build. Existing I/O
is left alone. Check the `lustre-loader` log for `Lustre node startup blocked`.
Leave the stamp intact and use the original node driver to finish unmounting.
This also applies the first time a node moves from an unstamped release.

On an idle node the loader records the new generation under the client lock
and verifies the requested module and LNet before allowing mounts. The stamp
survives pod replacement but, with the default host path, not node reboot.
`activation-incomplete` has a separate purpose: it protects fresh mounts
during a switch after the node driver has started.

An in-place **0.x to 1.x** upgrade is not supported. Stop new provisioning and
workloads, and let the **old** driver finish unpublishing before a clean driver
uninstall and reinstall. Follow the [safe teardown procedure](../charts/README.md#safe-teardown-procedure):
if data must survive, record the filesystem mappings and verify `Retain` on
the relevant PVs **before** deleting any claims. [Reattach retained filesystems](./static-provisioning.md#option-2-use-pv)
after reinstall. Do not bypass the uninstall guard. It protects volume
objects; it does not inspect node mounts.

**Starting with 1.0.0**, use the same installation method for updates. A
compatible patch or minor can be applied directly, including across skipped
releases. Helm and the extension chart compare the installed `CSIDriver`'s
`helm.sh/chart` label with the target **chart** version, not the image tag.
If the `CSIDriver` was deleted, a compatible upgrade or extension reconciliation
recreates it using the chart version and driver name from the release's controller
Deployment. If neither object identifies the installation, the upgrade stops.
The manifest installer compares the installed and target **manifest** release
labels. Neither replaces the controller Deployment during an ordinary upgrade.

A different major in either direction, an unidentifiable existing release,
or a switch between development snapshots and published releases stops the
upgrade before the driver is changed. Follow the migration instructions for
the release pair; not every major change requires a clean reinstall.
Use `--dry-run=server` for a Helm upgrade preview that can inspect the live
installation. Applying raw manifests skips the installer check; `helm rollback`
replays stored manifests without running the target chart's check. Older
installers and charts cannot enforce the new rule retroactively.

**Rollback:** Reverting the release does not immediately downgrade a busy
node's kernel module. Roll back in place only if the previous driver and its
userspace can serve **and clean up** the state already on the nodes. If just
one worker has a stranded mount, leave the healthy workers alone. A legacy
driver neither checks nor updates the generation. Do not let it create new
mounts during recovery and then rely on an earlier stamp to identify them.

## Recover a stranded mount on one node

Use this runbook when an application has stopped but its kubelet mount target
remains, and the node driver that created it has been removed. **Do not use it
for a healthy node still serving a compatible client.** First try normal cleanup: if the original
driver is still serving, or the new release explicitly supports cleaning up
that layout, let kubelet retry `NodeUnpublishVolume`. Do not replace a working
cleanup endpoint.

The procedure below was tested on **Ubuntu 24.04 (amd64)** with a **direct
mount created by v0.7.0**, Lustre `2.17.0_24_gf517bc4`, and the idle-upgrade
driver targeting `2.17.0_28_gc7c975e`. It restores just the original **node
plugin** long enough for kubelet to unpublish; it does not roll back the
release or require a manual host unmount. It has not been qualified for
staged volumes, other source releases or OS flavors, or an incompatible 1.x
layout.

### 1. Identify and isolate the affected workload

- Record the node, its original scheduling state, affected workload pod UIDs,
  exact kubelet publish targets, PVC/PV mappings and the driver version that
  created them. Keep the PVCs, PVs and backing filesystem. A loaded module
  version alone does not identify which driver created a mount.
- Coordinate with the application owner to checkpoint and stop or move the
  consumers. Cordon the affected node and pause anything that could request a
  new mount there, including pinned pods and DaemonSets. Cordon alone does
  not prevent all new mounts. A pod already terminating needs no second delete.
- Proceed only if **all** outstanding cleanup on this node belongs to the
  same known old layout. The old driver name, host socket paths, kubelet
  root, original settings, service account and permissions must still match.
  The old packages must be available for the running kernel. If you cannot
  establish this, keep the node cordoned and contact support.

### 2. Prepare the recovery pod

Use a private working directory and one Bash session. Set `CTX`, `NS`,
`NODE`, `CURRENT_DS` (the current Noble DaemonSet name), `RELEASE` (the old
Helm release name), and `OLD_VALUES` (the absolute path to the saved values).
Use an empty values file only if you know the defaults were used. Set `FILTER`
to the absolute path of the [v0.7.0 Noble renderer](./examples/render-v070-noble-recovery.jq).
The example assumes the default CSI identity and no custom entrypoint. For a
different installation use only a recovery procedure qualified for it.

```bash
set -euo pipefail
: "${CTX:?}" "${NS:?}" "${NODE:?}" "${CURRENT_DS:?}" "${RELEASE:?}" "${OLD_VALUES:?}" "${FILTER:?}"
k() { kubectl --context "$CTX" "$@"; }
DRIVER=azurelustre.csi.azure.com
KEY=azurelustre.csi.azure.com/recovery
HOLD="recovery-$(date -u +%s)"
REC="amlfs-$HOLD"
HOST=$(k get node "$NODE" -o json | jq -er --arg key "$KEY" '
  select(.status.nodeInfo.architecture == "amd64" and
    .metadata.labels["kubernetes.azure.com/os-sku-effective"] == "Ubuntu2404" and
    all(.spec.taints[]?; .key != $key)) | .metadata.labels["kubernetes.io/hostname"]')
KVER=$(k version -o json | jq -er '.serverVersion.gitVersion | ltrimstr("v")')
helm pull oci://mcr.microsoft.com/microsoft.azuremanagedlustre/azurelustre-csi-driver \
  --version 0.7.0 2>&1 | tee chart-pull.log
grep -Fx 'Digest: sha256:fd8445f43f5dc18011d833c4d862ffd8f35617f5c4b950209655434aeb9a752b' chart-pull.log
helm template "$RELEASE" ./azurelustre-csi-driver-0.7.0.tgz -n "$NS" \
  --kube-version "$KVER" -f "$OLD_VALUES" --show-only templates/node-daemonset-noble.yaml |
  k create --dry-run=client -n "$NS" -f - -o json |
  jq -e --arg host "$HOST" --arg ns "$NS" --arg pod "$REC" --arg hold "$HOLD" \
    -f "$FILTER" > recovery-pod.json
k create --dry-run=server -f recovery-pod.json -o name
```

Inspect the manifest before continuing. Its driver name and package settings
must match the mount you identified in step 1. It must create **one pod** on the
intended worker using the original CSI name and endpoint, not a second
installation. The renderer pins both plugin containers to the tested image
digest. It does not create RBAC, controller or storage objects. If admission
rejects the pod, do not disable policy. Keep `HOLD` and `REC` for the whole
recovery, including after an interruption.

### 3. Give the old node plugin exclusive use of the socket

Confirm that the taint key is unused, that the normal DaemonSet does **not**
tolerate the proposed taint (including wildcard tolerations), and that no
other installation manages the socket. Pause competing deployment changes.
Use `NoSchedule`, **not** `NoExecute`; the aim is to prevent a replacement CSI
pod without evicting other pods.

```bash
k -n "$NS" get ds "$CURRENT_DS" -o json | jq -e --arg key "$KEY" --arg hold "$HOLD" '
  def matches_hold:
    ((.effect // "") == "" or .effect == "NoSchedule") and
    (if .operator == "Exists" then ((.key // "") == "" or .key == $key)
     else .key == $key and .value == $hold end);
  all(.spec.template.spec.tolerations[]?; matches_hold | not)'
k cordon "$NODE"
k taint node "$NODE" "$KEY=$HOLD:NoSchedule"
k -n "$NS" get pods --field-selector "spec.nodeName=$NODE" -o wide
```

If a **non-serving or incompatible** node pod is still present, set
`AFFECTED_CSI_POD` to its name. Delete only that pod with normal grace, after
checking its node and DaemonSet owner. Skip this block if it is already gone.

```bash
DS_UID=$(k -n "$NS" get ds "$CURRENT_DS" -o jsonpath='{.metadata.uid}')
POD_UID=$(k -n "$NS" get pod "$AFFECTED_CSI_POD" -o json |
  jq -er --arg n "$NODE" --arg d "$DS_UID" \
    'select(.spec.nodeName==$n and any(.metadata.ownerReferences[]?; .uid==$d and .controller==true)) | .metadata.uid')
jq -n --arg uid "$POD_UID" '{apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:$uid}}' |
  k delete --raw "/api/v1/namespaces/$NS/pods/$AFFECTED_CSI_POD" -f - >/dev/null
k -n "$NS" wait --for=delete "pod/$AFFECTED_CSI_POD" --timeout=3m
```

Before creating the recovery pod, verify **both** that no competing node
plugin remains on this worker and that its registration is gone. An API
error is not proof of absence. Do not proceed until these checks succeed:

```bash
k -n "$NS" get pods -l app=csi-azurelustre-node --field-selector "spec.nodeName=$NODE" -o json |
  jq -e '.items | length == 0'
k get csinode "$NODE" -o json | jq -e --arg d "$DRIVER" 'all(.spec.drivers[]?; .name != $d)'
k create -f recovery-pod.json
k -n "$NS" wait --for=condition=Ready "pod/$REC" --timeout=7m
k get csinode "$NODE" -o json | jq -e --arg d "$DRIVER" 'any(.spec.drivers[]?; .name == $d)'
```

### 4. Verify unpublish, then restore the normal driver

The recovery pod runs the full old node plugin; **keep new workloads off
this node**. Let kubelet retry the original unpublish. For **each** affected
target, find a successful unpublish in the recovery driver's logs and verify
the target was removed. Then verify that local Lustre cleanup has finished:

```bash
: "${PUBLISH_TARGET:?Set to the exact absolute kubelet publish target recorded for the affected pod UID}"
k -n "$NS" logs "$REC" -c azurelustre |
  grep -F 'NodeUnpublishVolume: unmount volume' | grep -F -- "$PUBLISH_TARGET " | grep -F 'successfully'
k -n "$NS" exec "$REC" -c azurelustre -- test ! -e "$PUBLISH_TARGET"
k -n "$NS" exec "$REC" -c lustre-loader -- sh -ec \
  'test "$(cat /sys/module/lustre/refcnt)" = 0 && devices=$(timeout 5 lctl dl) && test -z "$devices"'
```

Only after all checks pass, remove the recovery pod. Wait for deregistration,
then remove only the taint added above. Leave the node cordoned.

```bash
k -n "$NS" delete pod "$REC" --wait=true --timeout=3m
k get csinode "$NODE" -o json | jq -e --arg d "$DRIVER" 'all(.spec.drivers[]?; .name != $d)'
k get node "$NODE" -o json | jq -e --arg key "$KEY" --arg v "$HOLD" \
  'any(.spec.taints[]?; .key == $key and .value == $v and .effect == "NoSchedule")'
k taint node "$NODE" "$KEY:NoSchedule-"
k -n "$NS" get pods -l app=csi-azurelustre-node --field-selector "spec.nodeName=$NODE" -o wide
```

Wait for the normal node pod on **this worker** to be Ready and registered
under the original CSI name. Verify the [loaded client matches the target](./csi-debug.md#check-loaded-client-versions).
Use a fresh pod pinned to this worker to write to a test volume or scratch
directory, and read the data from another mount. While cordoned, the test
pod needs a `node.kubernetes.io/unschedulable:NoSchedule` toleration. Uncordon
only if the node was originally schedulable and the checks pass; then resume
the workload.

**If cleanup does not complete**, leave the node cordoned and contact support
with the pod/PV identities, exact target paths, versions, events and node
driver logs. Do not force-delete pods, remove PVs/PVCs or finalizers, manually
unload the module, or use a debug pod to force-unmount or erase kubelet paths.
