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

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Run the actual lock and lifecycle functions, but never execute a host module
// or package-management command. All observations and changes are fixture files.
func loaderFixture(t *testing.T) func(string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	for _, sub := range []string{"bin", "state", "sys/lustre", "sys/lnet", "sys/obdclass"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, sub), 0o700))
	}
	for _, name := range []string{"flock", "timeout", "cat", "rm", "rmdir", "mkdir", "mv", "date", "sleep", "stat", "touch"} {
		p, err := exec.LookPath(name)
		require.NoError(t, err)
		require.NoError(t, os.Symlink(p, filepath.Join(bin, name)))
	}
	for name, stub := range map[string]string{
		"lctl":     `[[ "$1" == dl ]]; cat "$ROOT/devices"`,
		"modinfo":  `cat "$ROOT/package"`,
		"modprobe": `[[ "$1" == --show-depends ]]`,
		"lustre_rmmod": `[[ -f "$ROOT/state/activation-incomplete" ]]
echo unload >>"$ROOT/actions"
rm -f -- "$ROOT/sys/lustre/refcnt" "$ROOT/sys/lustre/version"
for m in lustre obdclass lnet; do
  if [[ "$m" == lnet && -e "$ROOT/leave-lnet" ]]; then continue; fi
  [[ ! -d "$ROOT/sys/$m" ]] || rmdir -- "$ROOT/sys/$m"
done`,
		"probe": `[[ "$1" == --locked && -f "$ROOT/state/activation-incomplete" ]]
echo health >>"$ROOT/actions"
[[ ! -e "$ROOT/fail-health" ]]`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\nset -eu\n"+stub+"\n"), 0o700)) // #nosec G306 -- executable test stub in t.TempDir
	}
	for name, value := range map[string]string{"sys/lustre/version": "old\n", "sys/lustre/refcnt": "0\n", "devices": "", "actions": "", "package": "2.17.0_28_gnew\n"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(value), 0o600))
	}
	return func(scenario string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "bash", "-eu", "-o", "pipefail", "-c", `source ./entrypoint.sh
client_dir=$ROOT/state
module_dir=$ROOT/sys
client_probe=$ROOT/bin/probe
LUSTRE_VERSION=2.17.0
CLIENT_SHA_SUFFIX=28-gnew
load_lnet() {
  if flock -sn "$client_dir/lustre-client.lock" cat /dev/null; then
    echo "module loading did not hold the exclusive lock" >&2
    return 1
  fi
  echo load >>"$ROOT/actions"
  mkdir -p "$module_dir/lustre" "$module_dir/lnet" "$module_dir/obdclass"
  wanted_module_version >"$module_dir/lustre/version"
  echo 0 >"$module_dir/lustre/refcnt"
}
`+scenario) // #nosec G204 -- constant test scenarios using only fixture paths and tools
		cmd.Env = []string{"PATH=" + bin, "ROOT=" + root}
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
}

func TestLoaderLivenessDuringModuleReplacement(t *testing.T) {
	loaderFixture(t)(`
loader_liveness_sample="$ROOT/last-observed-step"
expect_not_live() {
  if check_loader_liveness; then echo "Unexpected liveness: $1" >&2; return 1; fi
}
check_loader_liveness
rmdir "$module_dir/lnet"
touch -t 202601010000.01 "$client_dir/activation-incomplete"
expect_not_live "abandoned marker"
probe_under_lock() {
  check_loader_liveness
  for _ in {1..4}; do expect_not_live "same unload step"; done
  touch -t 202601010000.02 "$client_dir/activation-incomplete"
  check_loader_liveness
  for _ in {1..5}; do expect_not_live "stalled load"; done
}
try_client_lock -x probe_under_lock
touch -t 202601010000.03 "$client_dir/activation-incomplete"
expect_not_live "no switch owns the lock"
mkdir "$module_dir/lnet"
check_loader_liveness
`)
}

func TestLoaderStartupRefusesForeignBusyMountsEvenWithTheTargetModule(t *testing.T) {
	run := loaderFixture(t)
	run(`
wanted_module_version >"$module_dir/lustre/version"
echo 1 >"$module_dir/lustre/refcnt"
RECONCILE_INTERVAL_SECONDS=30
mountpoint() { [[ "$1" == -q && "$2" == "$client_dir" ]]; }
install_lustre_client() { [[ "$1" == full ]]; }
for previous in unrecorded 2; do
  if [[ "$previous" == 2 ]]; then echo 2 >"$client_dir/mount-state-generation"; fi
  # Stop at the first startup retry. Any activation or LNet repair before it is a failure.
  reconcile_lnet() { echo repair >>"$ROOT/actions"; }
  rc=0; ( sleep() { exit 76; }; run_loader ) || rc=$?
  [[ "$rc" == 76 && "$(recorded_mount_generation)" == "$previous" ]]
  [[ ! -e "$client_dir/activation-incomplete" && ! -s "$ROOT/actions" ]]
  if check_mount_generation; then echo 'foreign generation admitted at startup' >&2; exit 1; fi
done
# The previous driver finishes unpublishing. A zero refcount alone is not enough.
echo 0 >"$module_dir/lustre/refcnt"
echo '1 UP osc still-disconnecting' >"$ROOT/devices"
if try_client_lock -x claim_mount_generation; then exit 1; fi
[[ "$(recorded_mount_generation)" == 2 ]]
rm -- "$ROOT/devices"
if try_client_lock -x claim_mount_generation; then exit 1; fi
[[ "$(recorded_mount_generation)" == 2 && ! -s "$ROOT/actions" ]]
: >"$ROOT/devices"
try_client_lock -x claim_mount_generation
check_mount_generation
[[ -e "$client_dir/activation-incomplete" ]]
try_client_lock -x activate_client startup
[[ ! -e "$client_dir/activation-incomplete" && "$(cat "$ROOT/actions")" == $'load\nhealth' ]]
`)
}

func TestLoaderGenerationSurvivesRestartAndPermitsCompatibleBusyClient(t *testing.T) {
	run := loaderFixture(t)
	run(`
rm -r -- "$module_dir/lustre" "$module_dir/lnet" "$module_dir/obdclass"
try_client_lock -x claim_mount_generation
try_client_lock -x activate_client startup
check_mount_generation
[[ ! -e "$client_dir/activation-incomplete" ]]
`)
	run(`
echo 1 >"$module_dir/lustre/refcnt"
CLIENT_SHA_SUFFIX=29-gnewer
try_client_lock -x claim_mount_generation
check_mount_generation
rc=0; try_client_lock -x activate_client startup || rc=$?
[[ "$rc" == 75 && ! -e "$client_dir/activation-incomplete" ]]
[[ "$(loaded_lustre_version)" == 2.17.0_28_gnew && "$(cat "$ROOT/actions")" == $'load\nhealth' ]]
`)
}

func TestLoaderWaitsForLocalCleanupAndAPreparedTarget(t *testing.T) {
	run := loaderFixture(t)
	run(`
echo 1 >"$module_dir/lustre/refcnt"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 75 && ! -s "$ROOT/actions" && ! -e "$client_dir/activation-incomplete" ]]
echo 0 >"$module_dir/lustre/refcnt"
echo '1 UP osc still-disconnecting' >"$ROOT/devices"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 75 && ! -s "$ROOT/actions" && ! -e "$client_dir/activation-incomplete" ]]
: >"$ROOT/devices"
echo wrong-build >"$ROOT/package"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 1 && ! -s "$ROOT/actions" && "$(loaded_lustre_version)" == old && ! -e "$client_dir/activation-incomplete" ]]
wanted_module_version >"$ROOT/package"
try_client_lock -x activate_client running
try_client_lock -x activate_client running
[[ "$(cat "$ROOT/actions")" == $'unload\nload\nhealth' && "$(loaded_lustre_version)" == "$(wanted_module_version)" && ! -e "$client_dir/activation-incomplete" ]]
`)
}

func TestLoaderRecoversUnverifiedSwitchAfterRestart(t *testing.T) {
	run := loaderFixture(t)
	run(`
: >"$ROOT/fail-health"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 1 && -e "$client_dir/activation-incomplete" ]]
`)
	run(`
rm -- "$ROOT/fail-health"
try_client_lock -x activate_client startup
[[ "$(loaded_lustre_version)" == "$(wanted_module_version)" && ! -e "$client_dir/activation-incomplete" ]]
[[ "$(cat "$ROOT/actions")" == $'unload\nload\nhealth\nload\nhealth' ]]
`)
}

func TestLoaderShutdownReleasesLockWhileDevicesDisappear(t *testing.T) {
	run := loaderFixture(t)
	run(`
echo '1 UP mdc still-disconnecting' >"$ROOT/devices"
sleep() {
  [[ ! -s "$ROOT/actions" ]]
  flock -sn "$client_dir/lustre-client.lock" cat /dev/null
  : >"$ROOT/devices"
}
teardown_lnet
[[ "$(cat "$ROOT/actions")" == unload && ! -d "$module_dir/lustre" && -e "$client_dir/activation-incomplete" ]]
`)
}

func TestLoaderVerificationTimeoutAllowsCleanupAndRetry(t *testing.T) {
	run := loaderFixture(t)
	run(`
cat >"$client_probe" <<'PROBE'
#!/bin/bash
set -eu
[[ "$1" == --locked && -f "$ROOT/state/activation-incomplete" && ! -e /proc/self/fd/9 ]]
flock -sn "$ROOT/state/lustre-client.lock" cat /dev/null
rc=0; flock -xn -E 75 "$ROOT/state/lustre-client.lock" cat /dev/null || rc=$?
[[ "$rc" == 75 ]]
echo verified-locks >>"$ROOT/actions"
PROBE
# Run the probe and its lock checks in a real child. Inject only the deadline result.
timeout() {
  if [[ "${4:-}" == "$client_probe" && -e "$ROOT/expire-probe" ]]; then
    [[ "$1" == -k && "$2" == 1s && "$3" == 10s ]] || { echo "Unexpected probe deadline: $*" >&2; return 2; }
    shift 3
    "$@" || return $?
    return 124
  fi
  command timeout "$@"
}
: >"$ROOT/expire-probe"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 1 && -e "$client_dir/activation-incomplete" && "$(loaded_lustre_version)" == "$(wanted_module_version)" ]]
rm -- "$ROOT/expire-probe"
try_client_lock -x activate_client running
[[ ! -e "$client_dir/activation-incomplete" && "$(cat "$ROOT/actions")" == $'unload\nload\nverified-locks\nload\nverified-locks' ]]
`)
}

func TestLoaderDoesNotVerifyChangedActivationAfterLockConversion(t *testing.T) {
	for _, change := range []struct{ name, script string }{
		{"marker disappeared", `rm -- "$client_dir/activation-incomplete"`},
		{"loaded version changed", `echo other >"$module_dir/lustre/version"`},
	} {
		t.Run(change.name, func(t *testing.T) {
			loaderFixture(t)(`
flock() {
  command flock "$@" || return $?
  if [[ "$1" == -s ]]; then ` + change.script + `; fi
}
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" != 0 && "$(cat "$ROOT/actions")" == $'unload\nload' ]]
if [[ "$(loaded_lustre_version)" == other ]]; then [[ -e "$client_dir/activation-incomplete" ]]; fi
`)
		})
	}
}

func TestLoaderVerifiesRemovalBeforeLoadingReplacement(t *testing.T) {
	run := loaderFixture(t)
	run(`
: >"$ROOT/leave-lnet"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 1 && -e "$client_dir/activation-incomplete" && "$(cat "$ROOT/actions")" == unload ]]
rm -- "$ROOT/leave-lnet"
try_client_lock -x activate_client running
[[ ! -e "$client_dir/activation-incomplete" && "$(cat "$ROOT/actions")" == $'unload\nunload\nload\nhealth' ]]
`)
}
