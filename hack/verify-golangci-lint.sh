#!/usr/bin/env bash

# Copyright 2018 The Kubernetes Authors.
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
	# Preserve the verifier's existing --tool-version query.
	exec "${ROOT}/hack/ensure-golangci-lint.sh" "$@"
fi

GOLANGCI_LINT_BIN=$("${ROOT}/hack/ensure-golangci-lint.sh")
echo "Linting Go sources with ${GOLANGCI_LINT_BIN}"
"${GOLANGCI_LINT_BIN}" run --timeout=10m

echo "Congratulations! Lint check completed for all Go source files."
