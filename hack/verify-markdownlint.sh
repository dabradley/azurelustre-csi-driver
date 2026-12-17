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

set -o errexit
set -o nounset
set -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "${ROOT}"

if ! command -v node >/dev/null 2>&1; then
  echo "Node.js is required for Markdown verification. Activate a supported Node.js release on PATH (see docs/csi-dev.md)." >&2
  exit 1
fi

readonly MARKDOWNLINT_SOURCE="${ROOT}/hack/tools/markdownlint"
MARKDOWNLINT_VERSION=$(node -p 'require(process.argv[1]).dependencies["markdownlint-cli"]' "${MARKDOWNLINT_SOURCE}/package.json")
if [[ ! "${MARKDOWNLINT_VERSION}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Pin markdownlint-cli to an exact release in ${MARKDOWNLINT_SOURCE}/package.json." >&2
  exit 1
fi

# npm checks engine requirements at install time, so reuse only on the same Node version.
node_version=$(node --version)
inputs_hash=$(cat "${MARKDOWNLINT_SOURCE}/package.json" "${MARKDOWNLINT_SOURCE}/package-lock.json" | sha256sum)
readonly MARKDOWNLINT_DIR="${ROOT}/_output/tools/markdownlint/${MARKDOWNLINT_VERSION}/${inputs_hash%% *}/${node_version}"
readonly MARKDOWNLINT_BIN="${MARKDOWNLINT_DIR}/node_modules/.bin/markdownlint"

markdownlint_version_matches() {
  local installed_version
  [[ -x "${MARKDOWNLINT_BIN}" ]] &&
    installed_version=$("${MARKDOWNLINT_BIN}" --version) &&
    [[ "${installed_version}" == "${MARKDOWNLINT_VERSION}" ]]
}

if [[ ! -f "${MARKDOWNLINT_DIR}/.installed" ]] || ! markdownlint_version_matches; then
  if ! command -v npm >/dev/null 2>&1; then
    echo "npm is required to install markdownlint. Install npm for your Node.js release and make it available on PATH." >&2
    exit 1
  fi

  mkdir -p "${MARKDOWNLINT_DIR}"
  rm -f "${MARKDOWNLINT_DIR}/.installed"
  cp "${MARKDOWNLINT_SOURCE}/package.json" "${MARKDOWNLINT_SOURCE}/package-lock.json" "${MARKDOWNLINT_DIR}/"
  echo "Installing markdownlint-cli ${MARKDOWNLINT_VERSION} ..."
  (
    cd "${MARKDOWNLINT_DIR}"
    npm ci --engine-strict --ignore-scripts --no-audit --no-fund
  )
  if ! markdownlint_version_matches; then
    echo "Expected markdownlint-cli ${MARKDOWNLINT_VERSION} after npm ci in ${MARKDOWNLINT_DIR}." >&2
    exit 1
  fi
  touch "${MARKDOWNLINT_DIR}/.installed"
fi

echo "Verifying markdownlint ${MARKDOWNLINT_VERSION}"

# Collect markdown files tracked by git, excluding vendor only
files_output=$(git ls-files '*.md' ':!vendor/')
FILES=()
if [[ -n "${files_output}" ]]; then
  while IFS= read -r f; do
    FILES+=("${f}")
  done <<< "${files_output}"
fi

if [[ ${#FILES[@]} -eq 0 ]]; then
  echo "No markdown files found."
  exit 0
fi

RES=0
if ! "${MARKDOWNLINT_BIN}" "${FILES[@]}"; then
  RES=1
fi

if [[ "${RES}" -eq 0 ]]; then
  echo "Congratulations! All Markdown files have been linted."
fi
exit "${RES}"
