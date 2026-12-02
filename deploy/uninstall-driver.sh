#!/usr/bin/env bash

# Copyright 2020 The Kubernetes Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

readonly driver_name="azurelustre.csi.azure.com"

usage() {
  echo "Usage: $0 [--force]"
}

force=false
while (($# > 0)); do
  case "$1" in
    --force)
      force=true
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      echo "Unknown argument: $1" >&2
      exit 2
      ;;
  esac
  shift
done

if [[ "${force}" == "true" ]]; then
  echo "WARNING: --force skips the PersistentVolume safety check." >&2
else
  readonly pv_jsonpath="{range .items[?(@.spec.csi.driver==\"${driver_name}\")]}{.metadata.name}{\"\\n\"}{end}"
  if ! persistent_volumes=$(kubectl get persistentvolumes -o="jsonpath=${pv_jsonpath}"); then
    echo "ERROR: could not list PersistentVolumes; blocking uninstall." >&2
    echo "Resolve Kubernetes API access or rerun with --force to bypass the safety check." >&2
    exit 1
  fi

  if [[ -n "${persistent_volumes}" ]]; then
    echo "ERROR: PersistentVolumes still use CSI driver ${driver_name}:" >&2
    printf '%s\n' "${persistent_volumes}" >&2
    echo "Delete these volumes before uninstalling, or rerun with --force to bypass the safety check." >&2
    exit 1
  fi
fi

# Namespace the driver was installed into. Must match the value used at install
# time (defaults to kube-system). Override via NAMESPACE=<ns>.
NAMESPACE="${NAMESPACE:-kube-system}"

# Check the cluster-scoped driver too, in case Helm removed the workloads
# but left its release's CSIDriver object behind.
helm_release="$(kubectl get csidrivers.storage.k8s.io "${driver_name}" \
  --ignore-not-found -o='jsonpath={.metadata.annotations.meta\.helm\.sh/release-name}')"
if [[ -n "${helm_release}" ]]; then
  echo "ERROR: ${driver_name} belongs to Helm release ${helm_release}. Use the Helm or AKS extension uninstall procedure." >&2
  exit 1
fi

# Other namespaces can still depend on the cluster-scoped resources.
existing_ns=""
for selector in \
  "app.kubernetes.io/name=azurelustre-csi-driver" \
  "app.kubernetes.io/part-of=azurelustre-csi-driver" \
  "app in (csi-azurelustre-controller,csi-azurelustre-node)"; do
  workloads="$(kubectl get deployments.apps,daemonsets.apps,pods --all-namespaces \
    -l "${selector}" -o jsonpath='{range .items[*]}{.metadata.namespace}{"\t"}{.metadata.labels.app\.kubernetes\.io/managed-by}{"\n"}{end}')"
  if grep -q $'\tHelm$' <<<"${workloads}"; then
    echo "ERROR: Helm-managed Azure Lustre CSI workloads exist. Use the Helm or AKS extension uninstall procedure." >&2
    exit 1
  fi
  existing_ns+="$(cut -f 1 <<<"${workloads}")"$'\n'
done
other_ns="$(printf '%s' "${existing_ns}" | sort -u | sed '/^$/d' \
  | grep -Fvx -- "${NAMESPACE}" || true)"
if [[ -n "${other_ns}" && "${FORCE:-0}" != "1" ]]; then
  echo "Error: Azure Lustre CSI driver workloads exist in other namespace(s): ${other_ns//$'\n'/ }" >&2
  echo "Re-run with NAMESPACE set to the install namespace. Refusing to delete shared" >&2
  echo "cluster-scoped CSIDriver/ClusterRoles while workloads remain elsewhere (set FORCE=1 to override)." >&2
  exit 1
fi

legacy_node="$(kubectl get daemonsets.apps csi-azurelustre-node -n "${NAMESPACE}" \
  --ignore-not-found -o jsonpath='{.metadata.name}{"\t"}{.metadata.labels.app}')"
if [[ -n "${legacy_node}" && "${legacy_node}" != $'csi-azurelustre-node\tcsi-azurelustre-node' ]]; then
  echo "ERROR: Unlabeled legacy DaemonSet csi-azurelustre-node exists in ${NAMESPACE}." >&2
  echo "Follow the uninstall instructions for your installed release before reinstalling." >&2
  exit 1
fi

echo "Uninstalling Azure Lustre CSI driver from namespace ${NAMESPACE} ..."
if [[ -n "${legacy_node}" ]]; then
  kubectl delete daemonset/csi-azurelustre-node -n "${NAMESPACE}" --ignore-not-found
fi
kubectl delete -n "${NAMESPACE}" --ignore-not-found \
  deployment/csi-azurelustre-controller \
  poddisruptionbudget/csi-azurelustre-controller \
  daemonset/csi-azurelustre-node-jammy \
  daemonset/csi-azurelustre-node-noble \
  daemonset/csi-azurelustre-node-azurelinux3 \
  configmap/csi-azurelustre-entrypoint \
  rolebinding/csi-azurelustre-csi-provisioner-role-cfg \
  role/csi-azurelustre-external-provisioner-cfg \
  serviceaccount/csi-azurelustre-controller-sa \
  serviceaccount/csi-azurelustre-node-sa

# Include provisioner and secret RBAC names used by older manifest releases.
kubectl delete --ignore-not-found \
  "csidriver/${driver_name}" \
  clusterrolebinding/csi-azurelustre-csi-provisioner-binding \
  clusterrole/csi-azurelustre-external-provisioner-role \
  clusterrolebinding/csi-azurelustre-node-binding \
  clusterrole/csi-azurelustre-node-role \
  clusterrolebinding/azurelustre-csi-provisioner-binding \
  clusterrole/azurelustre-external-provisioner-role \
  clusterrolebinding/csi-azurelustre-provisioner-binding \
  clusterrolebinding/csi-azurelustre-controller-secret-binding \
  clusterrole/csi-azurelustre-controller-secret-role \
  clusterrolebinding/csi-azurelustre-node-secret-binding \
  clusterrole/csi-azurelustre-node-secret-role

echo 'Uninstalled Azure Lustre CSI driver successfully.'
