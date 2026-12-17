#!/usr/bin/env bash

# Copyright 2019 The Kubernetes Authors.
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
cd "${ROOT}"

if [[ $# -ne 0 ]]; then
  echo "Usage: $0" >&2
  exit 2
fi
readonly MISSPELL_VERSION="v0.3.4"
readonly MISSPELL_DIR="${ROOT}/_output/tools/misspell/${MISSPELL_VERSION}"
readonly MISSPELL_BIN="${MISSPELL_DIR}/misspell"

installed_version=""
if [[ -x "${MISSPELL_BIN}" ]]; then
  installed_version=$("${MISSPELL_BIN}" -v 2>&1) || installed_version=""
fi
if [[ "${installed_version}" != "${MISSPELL_VERSION}" ]]; then
  rm -rf "${MISSPELL_DIR}"
  mkdir -p "${MISSPELL_DIR}"
  echo "Installing misspell ${MISSPELL_VERSION} ..." >&2
  GOBIN="${MISSPELL_DIR}" go install -ldflags "-X main.version=${MISSPELL_VERSION}" "github.com/client9/misspell/cmd/misspell@${MISSPELL_VERSION}" >&2
fi

printf '%s\n' "${MISSPELL_BIN}"
