/*
Copyright 2026 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package hack_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVerifyMarkdownlintCache(t *testing.T) {
	script, err := os.ReadFile("verify-markdownlint.sh")
	require.NoError(t, err)
	root, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })
	require.NoError(t, root.MkdirAll("hack/tools/markdownlint", 0o700))
	require.NoError(t, root.WriteFile("hack/verify-markdownlint.sh", script, 0o600))
	require.NoError(t, root.WriteFile("hack/tools/markdownlint/package.json", []byte(`{"dependencies":{"markdownlint-cli":"1.0.0"}}`), 0o600))

	// An interrupted install can leave a working CLI before all dependencies are installed.
	const runVerifier = `
node() {
  if [[ "$1" == --version ]]; then echo "$MOCK_NODE"; else echo 1.0.0; fi
}
git() { echo README.md; }
npm() {
  cmp package.json "$ROOT/hack/tools/markdownlint/package.json"
  cmp package-lock.json "$ROOT/hack/tools/markdownlint/package-lock.json"
  mkdir -p node_modules/.bin
  printf '#!/bin/sh\necho 1.0.0\n' >node_modules/.bin/markdownlint
  chmod +x node_modules/.bin/markdownlint
  if [[ "$MOCK_NPM" == offline ]]; then
    echo "npm offline" >&2
    return 1
  fi
}
source hack/verify-markdownlint.sh
`
	steps := []struct {
		name, node, transitiveVersion, npm string
		expectInstallFailure               bool
	}{
		{"cold install", "v24.15.0", "1.0.0", "online", false},
		{"warm cache works offline", "v24.15.0", "1.0.0", "offline", false},
		{"lock-only change requires install", "v24.15.0", "1.0.1", "offline", true},
		{"partial install cannot be reused", "v24.15.0", "1.0.1", "offline", true},
		{"retry installs new lock", "v24.15.0", "1.0.1", "online", false},
		{"different Node must recheck engines", "v22.22.2", "1.0.1", "offline", true},
	}
	for _, step := range steps {
		lock := `{"packages":{"node_modules/example":{"version":"` + step.transitiveVersion + `"}}}`
		require.NoError(t, root.WriteFile("hack/tools/markdownlint/package-lock.json", []byte(lock), 0o600))
		t.Setenv("MOCK_NODE", step.node)
		t.Setenv("MOCK_NPM", step.npm)
		cmd := exec.CommandContext(t.Context(), "bash", "-c", runVerifier)
		cmd.Dir = root.Name()
		output, err := cmd.CombinedOutput()
		if step.expectInstallFailure {
			require.Error(t, err, "%s: %s", step.name, output)
			require.Contains(t, string(output), "npm offline", step.name)
		} else {
			require.NoError(t, err, "%s: %s", step.name, output)
		}
	}
}
