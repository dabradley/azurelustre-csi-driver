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

set -o errexit
set -o nounset
set -o pipefail

# cd to the root path
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "${ROOT}"

if [[ $# -ne 0 ]]; then
  echo "Usage: $0" >&2
  exit 2
fi
MISSPELL_BIN=$("${ROOT}/hack/ensure-misspell.sh")

# check spelling
TMP_DIR=$(mktemp -d)
trap 'echo "Cleaning up..."; rm -rf "${TMP_DIR}"' EXIT
RES=0
echo "Checking spelling with ${MISSPELL_BIN}..."
ERROR_LOG="${TMP_DIR}/errors.log"
git ls-files -z ':!vendor/**' | xargs -0 -- "${MISSPELL_BIN}" > "${ERROR_LOG}"
if [[ -s "${ERROR_LOG}" ]]; then
  sed 's/^/error: /' "${ERROR_LOG}" # add 'error' to each line to highlight in e2e status
  echo "Found spelling errors!"
  RES=1
fi
exit "${RES}"
