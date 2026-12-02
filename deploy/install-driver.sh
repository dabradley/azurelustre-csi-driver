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

readonly stable_release="v0.7.0"
readonly upstream="https://raw.githubusercontent.com/kubernetes-sigs/azurelustre-csi-driver"
CONFIGMAP_NAME="csi-azurelustre-entrypoint"

# Namespace the driver is installed into. Defaults to kube-system to preserve
# historical behavior. Override (e.g. NAMESPACE=azurelustre-system) to install
# into a dedicated namespace; the manifests' hardcoded namespace is rewritten at
# apply time and the namespace is created if it does not already exist.
NAMESPACE="${NAMESPACE:-kube-system}"

function usage {
    echo "Usage: $0 [--custom-entrypoint <file>] [tag|main|local]"
    echo
    echo "Omit the argument or pass 'main' to install the default release (${stable_release})."
    echo "Pass an official release tag (vX.Y.Z or refs/tags/vX.Y.Z) to install that release."
    echo "For a branch or commit, check it out and run ./deploy/install-driver.sh local."
    echo
    echo "Options:"
    echo "  --custom-entrypoint <file>  Use a custom entrypoint script via ConfigMap instead of the"
    echo "                              built-in entrypoint. The file will be mounted into the CSI driver"
    echo "                              containers. Without this flag, the built-in entrypoint is used."
    echo
    echo "Example:"
    echo "$0 # install ${stable_release} (default)"
    echo "$0 ${stable_release} # install a specific release"
    echo "$0 local # use manifests from the current checkout"
    echo "$0 --custom-entrypoint ./my-entrypoint.sh ${stable_release} # use the installed driver's release tag"
    exit 1
}

custom_entrypoint=""

# Parse --custom-entrypoint flag (must come before positional args)
while [[ "$#" -gt 0 ]]; do
  case "$1" in
    --custom-entrypoint)
      if [[ "$#" -lt 2 ]]; then
        echo "Error: --custom-entrypoint requires a file path argument."
        usage
      fi
      custom_entrypoint="$2"
      shift 2
      ;;
    --help)
      usage
      ;;
    *)
      break
      ;;
  esac
done

if [[ "$#" -gt 1 ]]; then
  usage
fi

ref="${1-main}"
if [[ "${ref}" == main ]]; then
  ref="${stable_release}"
fi

if [[ -n "${custom_entrypoint}" && ! -f "${custom_entrypoint}" ]]; then
  echo "Error: Custom entrypoint file not found: ${custom_entrypoint}" >&2
  exit 1
fi

release_installer=""
if [[ "${ref}" == local ]]; then
  repo="$(git rev-parse --show-toplevel)/deploy"
  if [[ ! -f "${repo}/install-driver.sh" ]]; then
    echo "Error: Expected a regular installer file at ${repo}/install-driver.sh." >&2
    exit 1
  fi
else
  ref="${ref#refs/tags/}"
  if [[ ! "${ref}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[[:alnum:].-]+)?$ ]]; then
    echo "Error: Expected an official release tag, 'main' or 'local'." >&2
    echo "For a branch or commit, check it out and run ./deploy/install-driver.sh local." >&2
    exit 1
  fi

  # Installers through v0.7.x hardcode kube-system.
  if [[ "${ref}" == v0.[0-7].* && "${NAMESPACE}" != kube-system ]]; then
    echo "Error: ${ref} does not support a custom namespace with the manifest installer. Use Helm for that release." >&2
    exit 1
  fi

  repo="${upstream}/refs/tags/${ref}/deploy"
  # Only the downloaded installer should use its own manifest list.
  if [[ "${_AZURELUSTRE_INSTALLER_TAG:-}" != "${ref}" ]]; then
    release_dir="$(mktemp -d)"
    release_installer="${release_dir}/install-driver.sh"
    trap 'rm -f -- "${release_installer}"; rmdir -- "${release_dir}"' EXIT
    if ! curl -fsSL --max-time 60 --output "${release_installer}" "${repo}/install-driver.sh" ||
       [[ ! -s "${release_installer}" ]]; then
      echo "Error: Could not download the installer for release ${ref} from ${repo}/install-driver.sh." >&2
      exit 1
    fi
  fi
fi

echo
echo "Installing Azure Lustre CSI Driver from ${ref} (${repo}) ..."
echo "Target namespace: ${NAMESPACE}"

# CSIDriver is cluster-scoped and has no install namespace. Check workloads too,
# including node-only/partial installs and older releases without standard labels.
# Do not suppress discovery errors: an unreadable cluster is not an empty cluster.
existing_driver="$(kubectl get csidrivers.storage.k8s.io azurelustre.csi.azure.com \
  --ignore-not-found -o name)"
existing_ns=""
for selector in \
  "app.kubernetes.io/name=azurelustre-csi-driver" \
  "app.kubernetes.io/part-of=azurelustre-csi-driver" \
  "app in (csi-azurelustre-controller,csi-azurelustre-node)"; do
  namespaces="$(kubectl get deployments.apps,daemonsets.apps,pods --all-namespaces \
    -l "${selector}" -o jsonpath='{range .items[*]}{.metadata.namespace}{"\n"}{end}')"
  existing_ns+="${namespaces}"$'\n'
done
existing_ns="$(printf '%s' "${existing_ns}" | sort -u | sed '/^$/d')"
other_ns="$(printf '%s\n' "${existing_ns}" | grep -Fvx -- "${NAMESPACE}" || true)"
if [[ -n "${other_ns}" ]]; then
  echo "Error: Azure Lustre CSI driver already installed in namespace(s): ${other_ns//$'\n'/ }" >&2
  echo "Uninstall it first (NAMESPACE=<ns> ./deploy/uninstall-driver.sh) or set" >&2
  echo "NAMESPACE to that namespace to upgrade in place. Concurrent installs in" >&2
  echo "multiple namespaces are not supported (cluster-scoped CSIDriver/RBAC are shared)." >&2
  exit 1
fi
if [[ -n "${existing_driver}" && -z "${existing_ns}" ]]; then
  echo "Error: CSIDriver azurelustre.csi.azure.com exists, but its install namespace cannot be determined." >&2
  echo "Inspect the existing install and remove any leftovers with uninstall-driver.sh before installing." >&2
  exit 1
fi

if [[ -n "${release_installer}" ]]; then
  release_args=()
  if [[ -n "${custom_entrypoint}" ]]; then
    release_args+=(--custom-entrypoint "${custom_entrypoint}")
  fi
  # Older installers need the qualified tag. The private marker keeps newer
  # installers from downloading themselves again for the same tag.
  _AZURELUSTRE_INSTALLER_TAG="${ref}" bash "${release_installer}" "${release_args[@]}" "refs/tags/${ref}"
  exit
fi

# A missing manifest must not leave the controller deleted during an upgrade.
manifest_files=(
  rbac-csi-azurelustre-controller.yaml
  rbac-csi-azurelustre-node.yaml
  csi-azurelustre-driver.yaml
  csi-azurelustre-controller.yaml
  pdb-csi-azurelustre-controller.yaml
  csi-azurelustre-node-jammy.yaml
  csi-azurelustre-node-noble.yaml
  csi-azurelustre-node-azurelinux3.yaml
)
manifests=()
for file in "${manifest_files[@]}"; do
  src="${repo}/${file}"
  if [[ "${ref}" == local ]]; then
    manifest="$(<"${src}")"
  elif ! manifest="$(curl -fsSL --max-time 60 "${src}")"; then
    echo "Error: Could not download manifest ${src}." >&2
    exit 1
  fi
  if [[ -z "${manifest}" ]]; then
    echo "Error: Empty manifest at ${src}." >&2
    exit 1
  fi
  manifests+=("${manifest}")
done

# Ensure the target namespace exists (kube-system always does; a custom
# namespace may not). Idempotent via server-side apply of a dry-run manifest.
if [[ "${NAMESPACE}" != "kube-system" ]]; then
  kubectl create namespace "${NAMESPACE}" --dry-run=client -o yaml | kubectl apply -f -
fi

# Handle custom entrypoint ConfigMap
configmap_changed="false"
if [[ -n "${custom_entrypoint}" ]]; then
  echo "Creating ConfigMap '${CONFIGMAP_NAME}' from custom entrypoint: ${custom_entrypoint}"
  kubectl create configmap "${CONFIGMAP_NAME}" \
    --from-file=entrypoint.sh="${custom_entrypoint}" \
    -n "${NAMESPACE}" --dry-run=client -o yaml | kubectl apply -f - | grep -q "configured\|created" && configmap_changed="true"
else
  # Clean up any previously created custom entrypoint ConfigMap
  if kubectl get configmap "${CONFIGMAP_NAME}" -n "${NAMESPACE}" &>/dev/null; then
    kubectl delete configmap "${CONFIGMAP_NAME}" -n "${NAMESPACE}"
    configmap_changed="true"
  fi
fi

# Clean up objects that an in-place upgrade would otherwise leave broken:
#   - the controller Deployment: its spec.selector gained labels in the chart
#     restructure, and selectors are immutable, so `kubectl apply` over an
#     existing controller fails ("field is immutable"). Delete and recreate it.
#   - the old monolithic node DaemonSet (now per-flavor csi-azurelustre-node-<flavor>)
#   - the un-prefixed RBAC role/binding (now fullname-prefixed csi-azurelustre-*)
kubectl delete -n "${NAMESPACE}" deployment csi-azurelustre-controller --ignore-not-found
kubectl delete -n "${NAMESPACE}" daemonset csi-azurelustre-node --ignore-not-found
kubectl delete clusterrolebinding azurelustre-csi-provisioner-binding --ignore-not-found
kubectl delete clusterrole azurelustre-external-provisioner-role --ignore-not-found
# Remove legacy secret RBAC (renamed without the -secret suffix after v0.4.0) so
# in-place upgrades revoke the unused secrets grants instead of leaving them behind.
kubectl delete clusterrole csi-azurelustre-controller-secret-role --ignore-not-found
kubectl delete clusterrolebinding csi-azurelustre-controller-secret-binding --ignore-not-found
kubectl delete clusterrole csi-azurelustre-node-secret-role --ignore-not-found
kubectl delete clusterrolebinding csi-azurelustre-node-secret-binding --ignore-not-found

for manifest in "${manifests[@]}"; do
  kubectl apply -f - <<<"${manifest//namespace: kube-system/namespace: ${NAMESPACE}}"
done

# Restart node DaemonSet pods only if the ConfigMap state changed.
# The custom entrypoint ConfigMap is only mounted into node DaemonSets,
# not the controller, so only node pods need restarting.
if [[ "${configmap_changed}" == "true" ]]; then
  echo "Custom entrypoint configuration changed, restarting node pods..."
  kubectl rollout restart daemonset csi-azurelustre-node-jammy -n "${NAMESPACE}"
  kubectl rollout restart daemonset csi-azurelustre-node-noble -n "${NAMESPACE}"
  kubectl rollout restart daemonset csi-azurelustre-node-azurelinux3 -n "${NAMESPACE}"
fi

kubectl rollout status deployment csi-azurelustre-controller -n "${NAMESPACE}" --timeout=300s
kubectl rollout status daemonset csi-azurelustre-node-jammy -n "${NAMESPACE}" --timeout=1800s
kubectl rollout status daemonset csi-azurelustre-node-noble -n "${NAMESPACE}" --timeout=1800s
kubectl rollout status daemonset csi-azurelustre-node-azurelinux3 -n "${NAMESPACE}" --timeout=1800s
echo 'Azure Lustre CSI driver installed successfully.'
