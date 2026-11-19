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

package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNamespaceGuards(t *testing.T) {
	tests := []struct {
		name         string
		driver       string
		nameNS       string
		partOfNS     string
		legacyNS     string
		discoveryErr string
		helmRelease  string
		legacyNode   string
		force        string
		defaultNS    bool
		installErr   string
		uninstallErr string
	}{
		{name: "fresh cluster"},
		{name: "default namespace upgrade", driver: "present", nameNS: "kube-system", defaultNS: true},
		{name: "same namespace upgrade", driver: "present", nameNS: "azurelustre-system"},
		{name: "partial same namespace install", partOfNS: "azurelustre-system"},
		{name: "legacy same namespace upgrade", driver: "present", legacyNS: "azurelustre-system"},
		{name: "node only other namespace", driver: "present", nameNS: "other", installErr: "already installed", uninstallErr: "workloads exist"},
		{name: "part of label only", partOfNS: "other", installErr: "already installed", uninstallErr: "workloads exist"},
		{name: "legacy labels only", legacyNS: "other", installErr: "already installed", uninstallErr: "workloads exist"},
		{name: "multiple namespaces", driver: "present", nameNS: "azurelustre-system\nother", installErr: "already installed", uninstallErr: "workloads exist"},
		{name: "mixed label generations", nameNS: "azurelustre-system", legacyNS: "other", installErr: "already installed", uninstallErr: "workloads exist"},
		{name: "orphan CSIDriver", driver: "present", installErr: "install namespace cannot be determined"},
		{name: "CSIDriver discovery failure", discoveryErr: "driver", installErr: "discovery failed", uninstallErr: "discovery failed"},
		{name: "name discovery failure", discoveryErr: "name", installErr: "discovery failed", uninstallErr: "discovery failed"},
		{name: "part of discovery failure", discoveryErr: "part-of", installErr: "discovery failed", uninstallErr: "discovery failed"},
		{name: "legacy discovery failure", discoveryErr: "legacy", installErr: "discovery failed", uninstallErr: "discovery failed"},
		{name: "explicit force cleanup", nameNS: "other", force: "1", installErr: "already installed"},
		{name: "force does not hide discovery errors", discoveryErr: "name", force: "1", installErr: "discovery failed", uninstallErr: "discovery failed"},
		{name: "Helm-owned CSIDriver", helmRelease: "azurelustre", uninstallErr: "belongs to Helm release azurelustre"},
		{name: "unlabeled legacy node requires legacy cleanup", legacyNode: "csi-azurelustre-node\t", uninstallErr: "Unlabeled legacy DaemonSet"},
	}

	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, script := range []string{"install", "uninstall"} {
				t.Run(script, func(t *testing.T) {
					dir := t.TempDir()
					log := filepath.Join(dir, "mutations")
					require.NoError(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(fakeKubectl), 0o700)) // #nosec G306 -- executable test stub in t.TempDir
					t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
					t.Setenv("NAMESPACE", "azurelustre-system")
					namespace := "azurelustre-system"
					if tt.defaultNS {
						t.Setenv("NAMESPACE", "")
						namespace = "kube-system"
					}
					t.Setenv("FORCE", tt.force)
					t.Setenv("TEST_DRIVER", tt.driver)
					t.Setenv("TEST_NAME_NS", tt.nameNS)
					t.Setenv("TEST_PART_OF_NS", tt.partOfNS)
					t.Setenv("TEST_LEGACY_NS", tt.legacyNS)
					t.Setenv("TEST_DISCOVERY_ERROR", tt.discoveryErr)
					t.Setenv("TEST_HELM_RELEASE", tt.helmRelease)
					t.Setenv("TEST_LEGACY_NODE", tt.legacyNode)
					t.Setenv("TEST_MUTATIONS", log)

					args := []string{filepath.Join(root, "deploy", script+"-driver.sh")}
					if script == "install" {
						args = append(args, "local")
					}
					cmd := exec.CommandContext(t.Context(), "bash", args...) // #nosec G204 -- only runs the repository's deployment scripts
					cmd.Dir = root
					output, runErr := cmd.CombinedOutput()
					wantErr := tt.installErr
					if script == "uninstall" {
						wantErr = tt.uninstallErr
					}
					if wantErr != "" {
						require.Error(t, runErr, "%s", output)
						require.Contains(t, string(output), wantErr)
						_, statErr := os.Stat(log)
						require.True(t, os.IsNotExist(statErr), "guard must fail before mutations: %v", statErr)
						return
					}
					require.NoError(t, runErr, "%s", output)
					mutations, readErr := os.ReadFile(log) // #nosec G304 -- log path is inside t.TempDir
					require.NoError(t, readErr)
					if script == "install" {
						require.Contains(t, string(mutations), "namespace: "+namespace)
						if !tt.defaultNS {
							require.NotContains(t, string(mutations), "namespace: kube-system")
						}
						applies := 9
						if tt.defaultNS {
							applies = 8
						}
						require.Equal(t, applies, strings.Count(string(mutations), "apply -f -\n"))
					} else {
						require.Contains(t, string(mutations), "delete -n "+namespace+" --ignore-not-found deployment/csi-azurelustre-controller")
						require.Contains(t, string(mutations), "daemonset/csi-azurelustre-node-noble")
						require.Contains(t, string(mutations), "clusterrolebinding/csi-azurelustre-provisioner-binding") // v0.7.0 name
						require.NotRegexp(t, `\b(pv|pvc|persistentvolumes?|persistentvolumeclaims?|storageclasses?)/`, string(mutations))
					}
				})
			}
		})
	}
}

func TestInstallSourceVerificationErrors(t *testing.T) {
	const unsupported = "Error: Expected an official release tag, 'main' or 'local'.\n" +
		"For a branch or commit, check it out and run ./deploy/install-driver.sh local."
	checkout := t.TempDir()
	localInstaller := filepath.Join(checkout, "deploy", "install-driver.sh")
	require.NoError(t, os.MkdirAll(localInstaller, 0o700)) // Exists, but is a directory.
	t.Setenv("TEST_CHECKOUT", checkout)
	t.Setenv("NAMESPACE", "")
	t.Setenv("_AZURELUSTRE_INSTALLER_TAG", "")

	for _, test := range []struct{ name, source, expectedStderr string }{
		{name: "branch", source: "development", expectedStderr: unsupported},
		{name: "qualified branch", source: "refs/heads/main", expectedStderr: unsupported},
		{name: "commit", source: strings.Repeat("a", 40), expectedStderr: unsupported},
		{name: "repository URL", source: "https://example.invalid/driver", expectedStderr: unsupported},
		{name: "main is not a release tag", source: "refs/tags/main", expectedStderr: unsupported},
		{name: "local is not a release tag", source: "refs/tags/local", expectedStderr: unsupported},
		{
			name:   "release installer timeout",
			source: "v0.7.0",
			expectedStderr: "curl: (28) Operation timed out\nError: Could not download the installer for release v0.7.0 from " +
				"https://raw.githubusercontent.com/kubernetes-sigs/azurelustre-csi-driver/refs/tags/v0.7.0/deploy/install-driver.sh.",
		},
		{
			name:           "local installer is not a regular file",
			source:         "local",
			expectedStderr: "Error: Expected a regular installer file at " + localInstaller + ".",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("TEST_SOURCE", test.source)
			cmd := exec.CommandContext(t.Context(), "bash", "-c", `
git() { printf '%s\n' "$TEST_CHECKOUT"; }
curl() { echo 'curl: (28) Operation timed out' >&2; return 28; }
kubectl() { echo 'unexpected kubectl call' >&2; exit 99; }
source ../../deploy/install-driver.sh "$TEST_SOURCE"
`)
			stdout, err := cmd.Output()
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr)
			require.Equal(t, 1, exitErr.ExitCode())
			require.Equal(t, test.expectedStderr, strings.TrimSpace(string(exitErr.Stderr)))
			require.Empty(t, string(stdout), "installer should stop before starting the install")
		})
	}
}

func TestInstallReleaseSelection(t *testing.T) {
	tests := []struct {
		name            string
		args            []string
		expectedTag     string
		missingManifest string
		namespace       string
		rejectNamespace bool
	}{
		{name: "legacy patch rejects custom namespace", args: []string{"v0.7.1"}, namespace: "azurelustre-system", rejectNamespace: true},
		{name: "qualified legacy tag rejects custom namespace", args: []string{"refs/tags/v0.7.0"}, namespace: "azurelustre-system", rejectNamespace: true},
		{name: "next minor honors custom namespace", args: []string{"v0.8.0"}, namespace: "azurelustre-system", expectedTag: "v0.8.0"},
		{name: "downloaded script without arguments"},
		{name: "main selects the default release", args: []string{"main"}},
		{name: "explicit release", args: []string{"v0.4.0"}, expectedTag: "v0.4.0"},
		{name: "qualified release", args: []string{"refs/tags/v0.4.0"}, expectedTag: "v0.4.0"},
		{name: "release candidate", args: []string{"v0.7.0-rc.1"}, expectedTag: "v0.7.0-rc.1"},
		{
			name: "missing last manifest leaves the cluster unchanged", args: []string{"v0.8.0"}, expectedTag: "v0.8.0",
			namespace: "azurelustre-system", missingManifest: "csi-azurelustre-node-azurelinux3.yaml",
		},
	}
	script, err := filepath.Abs("../../deploy/install-driver.sh")
	require.NoError(t, err)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "curl"), []byte(fakeReleaseCurl), 0o700)) // #nosec G306 -- executable test stub in t.TempDir
			require.NoError(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(fakeKubectl), 0o700))  // #nosec G306 -- executable test stub in t.TempDir
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("NAMESPACE", tt.namespace)
			t.Setenv("_AZURELUSTRE_INSTALLER_TAG", "")
			t.Setenv("TEST_RELEASE_INSTALLER", script)
			t.Setenv("TEST_MISSING_MANIFEST", tt.missingManifest)
			t.Setenv("TEST_DOWNLOADS", filepath.Join(dir, "downloads"))
			t.Setenv("TEST_MUTATIONS", filepath.Join(dir, "mutations"))
			for _, name := range []string{"TEST_DRIVER", "TEST_NAME_NS", "TEST_PART_OF_NS", "TEST_LEGACY_NS", "TEST_DISCOVERY_ERROR", "TEST_HELM_RELEASE", "TEST_LEGACY_NODE"} {
				t.Setenv(name, "")
			}
			cmd := exec.CommandContext(t.Context(), "bash", append([]string{script}, tt.args...)...) // #nosec G204 -- only runs the repository installer
			cmd.Dir = dir                                                                            // No checkout or manifests next to the working directory.
			output, runErr := cmd.CombinedOutput()
			fixtures, err := os.OpenRoot(dir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, fixtures.Close()) })
			downloads, err := fixtures.ReadFile("downloads")
			if tt.rejectNamespace {
				require.Error(t, runErr)
				require.Contains(t, string(output), strings.TrimPrefix(tt.args[0], "refs/tags/")+" does not support a custom namespace")
				require.ErrorIs(t, err, os.ErrNotExist, "must reject before downloading the release installer")
				_, err = fixtures.Stat("mutations")
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err)
			const upstreamTags = "https://raw.githubusercontent.com/kubernetes-sigs/azurelustre-csi-driver/refs/tags/"
			downloaded := strings.Split(strings.TrimSpace(string(downloads)), "\n")
			tag := tt.expectedTag
			if tag == "" {
				tag = strings.TrimSuffix(strings.TrimPrefix(downloaded[0], upstreamTags), "/deploy/install-driver.sh")
				require.Regexp(t, `^v[0-9]+\.[0-9]+\.[0-9]+$`, tag)
			}
			releaseDir := upstreamTags + tag + "/deploy/"
			require.Equal(t, releaseDir+"install-driver.sh", downloaded[0])
			require.Contains(t, string(output), "Downloaded installer received: refs/tags/"+tag+"\n")
			if tt.missingManifest != "" {
				require.Error(t, runErr, "%s", output)
				require.Contains(t, string(output), "Could not download manifest "+releaseDir+tt.missingManifest)
				_, err := fixtures.Stat("mutations")
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, runErr, "%s", output)
			require.Contains(t, downloaded, releaseDir+"csi-azurelustre-controller.yaml")
			for _, url := range downloaded[1:] {
				require.True(t, strings.HasPrefix(url, releaseDir), "expected a manifest from %s, downloaded %s", releaseDir, url)
			}
			if tt.namespace != "" {
				mutations, readErr := fixtures.ReadFile("mutations")
				require.NoError(t, readErr)
				require.Contains(t, string(mutations), "namespace: "+tt.namespace)
			}
		})
	}
}

const (
	fakeReleaseCurl = `#!/usr/bin/env bash
set -euo pipefail
url="${@: -1}"
printf '%s\n' "${url}" >>"${TEST_DOWNLOADS}"
if [[ "${url}" == */install-driver.sh ]]; then
  # A second script download would be recursive delegation.
  [[ "$(wc -l <"${TEST_DOWNLOADS}")" == 1 && "$4" == --output ]]
  # Prove that the downloaded script actually ran with the legacy-compatible ref.
  cat >"$5" <<'INSTALLER'
printf 'Downloaded installer received: %s\n' "$*"
INSTALLER
  cat "${TEST_RELEASE_INSTALLER}" >>"$5"
elif [[ "${url##*/}" == "${TEST_MISSING_MANIFEST}" ]]; then
  echo 'curl: (22) Not Found' >&2
  exit 22
else
  printf 'kind: Deployment\nmetadata:\n  namespace: kube-system\n'
fi
`
	// Reject unexpected reads so tests cannot silently miss a discovery path.
	fakeKubectl = `#!/usr/bin/env bash
set -euo pipefail

if [[ "$1" == get ]]; then
  case "$2" in
    csidrivers.storage.k8s.io)
      [[ "$3" == azurelustre.csi.azure.com && "$4" == --ignore-not-found ]]
      if [[ "${TEST_DISCOVERY_ERROR}" == driver ]]; then
        echo "discovery failed" >&2
        exit 1
      fi
      if [[ "$5" == -o=jsonpath=* ]]; then
        printf '%s' "${TEST_HELM_RELEASE}"
      elif [[ -n "${TEST_DRIVER}" ]]; then
        echo csidriver.storage.k8s.io/azurelustre.csi.azure.com
      fi
      ;;
    deployments.apps,daemonsets.apps,pods)
      [[ "$3" == --all-namespaces && "$4" == -l ]]
      case "$5" in
        app.kubernetes.io/name=azurelustre-csi-driver)
          key=name
          namespaces="${TEST_NAME_NS}"
          ;;
        app.kubernetes.io/part-of=azurelustre-csi-driver)
          key=part-of
          namespaces="${TEST_PART_OF_NS}"
          ;;
        "app in (csi-azurelustre-controller,csi-azurelustre-node)")
          key=legacy
          namespaces="${TEST_LEGACY_NS}"
          ;;
        *) echo "unexpected selector: $5" >&2; exit 1 ;;
      esac
      if [[ "${TEST_DISCOVERY_ERROR}" == "${key}" ]]; then
        echo "discovery failed" >&2
        exit 1
      fi
      printf '%s\n' "${namespaces}"
      ;;
    configmap) exit 1 ;;
    daemonsets.apps) printf '%s' "${TEST_LEGACY_NODE}" ;;
    persistentvolumes) ;;
    *) echo "unexpected read: $*" >&2; exit 1 ;;
  esac
  exit 0
fi

printf '%s\n' "$*" >> "${TEST_MUTATIONS}"
case "$1" in
  create) printf 'kind: Namespace\nmetadata:\n  name: azurelustre-system\n' ;;
  apply|delete)
    if [[ "$2" == -f && "$3" == - ]]; then
      cat >> "${TEST_MUTATIONS}"
    fi
    ;;
  rollout) ;;
  *) echo "unexpected mutation: $*" >&2; exit 1 ;;
esac
`
)
