#!/usr/bin/env bash

# Copyright 2026 The Kubernetes Authors.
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

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
# renovate: datasource=github-releases
readonly YQ_VERSION="v4.55.1"
# renovate: datasource=github-release-attachments digestVersion=v4.55.1
readonly YQ_SHA256_AMD64="6e92be74575f4a03255b0aff9f7fcba37071a26c955387d4f62ca21ed4e190e9"
# renovate: datasource=github-release-attachments digestVersion=v4.55.1
readonly YQ_SHA256_ARM64="69d0349df0e6b6bcedc7261d4672c09169505fbbbce277e4a20dcec8ee7580e9"
readonly YQ_DIR="${ROOT}/_output/tools/yq/${YQ_VERSION}"
readonly YQ_BIN="${YQ_DIR}/yq"

installed_version=""
if [[ -x "${YQ_BIN}" ]]; then
  installed_version=$("${YQ_BIN}" --version 2>&1) || installed_version=""
fi
if [[ "${installed_version}" != *"version ${YQ_VERSION}" ]]; then
  arch=$(uname -m)
  case "${arch}" in
    x86_64)
      arch="amd64"
      checksum="${YQ_SHA256_AMD64}"
      ;;
    aarch64 | arm64)
      arch="arm64"
      checksum="${YQ_SHA256_ARM64}"
      ;;
    *)
      echo "Unsupported architecture: ${arch}, must be x86_64 or aarch64" >&2
      exit 1
      ;;
  esac

  temp_dir=$(mktemp -d)
  trap 'rm -rf "${temp_dir}"' EXIT
  artifact="yq_linux_${arch}"

  "${ROOT}/hack/tools/download-verified.sh" \
    "https://github.com/mikefarah/yq/releases/download/${YQ_VERSION}/${artifact}" \
    "${checksum}" \
    "${temp_dir}/${artifact}"
  mkdir -p "${YQ_DIR}"
  install -m 0755 "${temp_dir}/${artifact}" "${YQ_BIN}"
fi

printf '%s\n' "${YQ_BIN}"
