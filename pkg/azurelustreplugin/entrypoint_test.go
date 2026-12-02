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
	for _, sub := range []string{"bin", "state", "sys/lustre", "sys/lnet", "sys/ksocklnd", "sys/mgc", "sys/obdclass"} {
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
for m in lustre mgc obdclass ksocklnd lnet; do
  if [[ "$m" == lnet && -e "$ROOT/leave-lnet" ]]; then continue; fi
  [[ ! -d "$ROOT/sys/$m" ]] || rmdir -- "$ROOT/sys/$m"
done`,
		"probe": `[[ "$1" == --locked ]]
if [[ ! -f "$ROOT/state/activation-incomplete" ]]; then exit 0; fi
echo health >>"$ROOT/actions"
[[ ! -e "$ROOT/fail-health" ]]`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\nset -eu\n"+stub+"\n"), 0o700)) // #nosec G306 -- executable test stub in t.TempDir
	}
	for name, value := range map[string]string{"sys/lustre/version": "old\n", "sys/lustre/refcnt": "0\n", "state/mount-state-generation": "1\n", "devices": "", "actions": "", "package": "2.17.0_28_gnew\n"} {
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
switch_reply_matches() { [[ ! -e "$ROOT/lease-busy" ]]; }
load_lnet() {
  if flock -sn "$client_dir/lustre-client.lock" cat /dev/null; then
    echo "module loading did not hold the exclusive lock" >&2
    return 1
  fi
  echo load >>"$ROOT/actions"
  mkdir -p "$module_dir/lustre" "$module_dir/lnet" "$module_dir/ksocklnd" "$module_dir/mgc" "$module_dir/obdclass"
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

func TestLoaderWaitsForLeaseWithoutBlockingNewMounts(t *testing.T) {
	loaderFixture(t)(`
: >"$ROOT/lease-busy"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 75 && ! -s "$ROOT/actions" && ! -e "$client_dir/activation-incomplete" ]]
request=$(<"$client_dir/switch-request")
[[ "$request" == "claim "* ]]
# A workload arrived before the driver acknowledged the claim. Give it back
# without unloading the old client or gating publishes.
echo 1 >"$module_dir/lustre/refcnt"
rm "$ROOT/lease-busy"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 75 && ! -s "$ROOT/actions" && "$(<"$client_dir/switch-request")" == "done ${request#claim }" ]]
echo 0 >"$module_dir/lustre/refcnt"
: >"$ROOT/fail-health"
rc=0; try_client_lock -x activate_client running || rc=$?
[[ "$rc" == 1 && -e "$client_dir/activation-incomplete" && "$(<"$client_dir/switch-request")" == "claim "* ]]
rm "$ROOT/fail-health"
try_client_lock -x activate_client running
[[ ! -e "$client_dir/activation-incomplete" && "$(<"$client_dir/switch-request")" == "done "* ]]
`)
}

func TestLoaderStartupRefusesForeignBusyMountsEvenWithTheTargetModule(t *testing.T) {
	run := loaderFixture(t)
	run(`
rm -- "$client_dir/mount-state-generation"
wanted_module_version >"$module_dir/lustre/version"
echo 1 >"$module_dir/lustre/refcnt"
RECONCILE_INTERVAL_SECONDS=30
mountpoint() { [[ "$1" == -q && "$2" == "$client_dir" ]]; }
install_lustre_client() { [[ "$1" == utils ]]; }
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

func TestClientStatusDistinguishesPackageUseAndVerification(t *testing.T) {
	loaderFixture(t)(`
detect_os_family() { echo "The status command must not run host setup" >&2; exit 1; }
expect_status() {
  local actual expected
  actual=$(main --client-status)
  printf -v expected '%s\t%s\t%s' "$1" "$(wanted_module_version)" "$2"
  [[ "$actual" == "$expected" ]] || { echo "expected '$expected', received '$actual'" >&2; return 1; }
}
lock="$client_dir/lustre-client.lock"
if (main --client-status); then exit 1; fi
[[ ! -e "$lock" ]]
: >"$lock"
echo 1 >"$module_dir/lustre/refcnt"
rm -- "$ROOT/package"
expect_status old target-not-prepared
wanted_module_version >"$ROOT/package"
expect_status old waiting-for-idle
echo unknown >"$module_dir/lustre/refcnt"
expect_status old usage-unknown
echo 0 >"$module_dir/lustre/refcnt"
echo 'UP osc disconnecting' >"$ROOT/devices"
expect_status old waiting-for-idle
rm -- "$ROOT/devices"
expect_status old usage-unknown
: >"$ROOT/devices"
expect_status old ready-to-activate
: >"$client_dir/activation-incomplete"
expect_status old activation-incomplete
wanted_module_version >"$module_dir/lustre/version"
rm -- "$ROOT/package"
expect_status "$(wanted_module_version)" awaiting-verification
[[ -f "$client_dir/activation-incomplete" ]]
rm -- "$client_dir/activation-incomplete"
expect_status "$(wanted_module_version)" current
rm -- "$client_dir/mount-state-generation"
expect_status "$(wanted_module_version)" 'generation-mismatch(unrecorded/1)'
echo 2 >"$client_dir/mount-state-generation"
expect_status "$(wanted_module_version)" 'generation-mismatch(2/1)'
exec 8<"$lock"; flock -xn 8
expect_status unknown changing
[[ "$(recorded_mount_generation)" == 2 && ! -s "$ROOT/actions" ]]
`)
}

func TestLoaderGenerationSurvivesRestartAndPermitsCompatibleBusyClient(t *testing.T) {
	run := loaderFixture(t)
	run(`
rm -- "$client_dir/mount-state-generation"
rm -r -- "$module_dir/lustre" "$module_dir/lnet" "$module_dir/ksocklnd" "$module_dir/mgc" "$module_dir/obdclass"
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

func TestLoaderStartupServesCompatibleClientWhileKernelPackageIsMissing(t *testing.T) {
	run := loaderFixture(t)
	run(`
echo 1 >"$client_dir/mount-state-generation"
echo 1 >"$module_dir/lustre/refcnt"
rm -- "$ROOT/package"
osFamily=ubuntu
RECONCILE_INTERVAL_SECONDS=30
mountpoint() { [[ "$1" == -q && "$2" == "$client_dir" ]]; }
setup_pmc_repo() { :; }
prepare_depmod_stub() { :; }
uname() { echo test-kernel; }
sleep() { :; }
function /app/useAzureAptMirror.sh() {
  # A slow repository must not hold off new CSI operations.
  flock -xn "$client_dir/lustre-client.lock" cat /dev/null || { echo "Package download held the client lock"; exit 1; }
  [[ "$1" == --download && "$2" =~ ^[1-9][0-9]*$ ]] || { echo "Unexpected mirror arguments: $*"; exit 1; }
  shift 2
  if [[ "$1" == amlfs-lustre-client-2.17.0-28-gnew=test-kernel ]]; then
    : >"$ROOT/refreshed"
    [[ -e "$ROOT/published" ]] || return 1
  fi
  printf '%s\n' "$*" >"$ROOT/cached"
}
install_pkg() {
  flock -xn "$client_dir/lustre-client.lock" cat /dev/null || { echo "Package install held the client lock"; exit 1; }
  [[ -f "$ROOT/cached" && "$(<"$ROOT/cached")" == "$*" ]] || { echo "Tried to install uncached packages: $*"; exit 1; }
  case "$1" in
    lustre-client-2.17.0-28-gnew) : >"$ROOT/utils";;
    amlfs-lustre-client-2.17.0-28-gnew=test-kernel)
      wanted_module_version >"$ROOT/package";;
    *) echo "Unexpected package: $*"; exit 1;;
  esac
}
cycle=0
reconcile_and_wait() {
  echo "Cycle $cycle: loaded=$(loaded_lustre_version), refs=$(lustre_module_refcnt)"
  check_mount_generation
  [[ -f "$ROOT/utils" && ! -e "$client_dir/activation-incomplete" ]]
  case "$cycle" in
    0) # Busy startup: the resident stack is available to other lock holders.
      [[ "$(loaded_lustre_version)" == old && "$(lustre_module_refcnt)" == 1 && ! -s "$ROOT/actions" ]]
      try_client_lock -s cat "$module_dir/lustre/version"
      echo 0 >"$module_dir/lustre/refcnt";;
    1) # Even when idle, don't discard the working client before its replacement exists.
      [[ "$(loaded_lustre_version)" == old && ! -s "$ROOT/actions" && -e "$ROOT/refreshed" ]]
      echo 1 >"$module_dir/lustre/refcnt"
      : >"$ROOT/published";;
    2) # The package has arrived but a new workload holds the resident module.
      [[ -f "$ROOT/package" && "$(loaded_lustre_version)" == old && ! -s "$ROOT/actions" ]]
      echo 0 >"$module_dir/lustre/refcnt";;
    3)
      [[ "$(loaded_lustre_version)" == "$(wanted_module_version)" && "$(cat "$ROOT/actions")" == $'unload\nload\nhealth' ]]
      exit 0;;
    *) echo "Loader did not activate the available target"; exit 1;;
  esac
  cycle=$((cycle + 1))
}
run_loader
echo "Loader exited before activation"; exit 1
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
rm -- "$ROOT/fail-health" "$ROOT/package"
mountpoint() { [[ "$1" == -q && "$2" == "$client_dir" ]]; }
install_lustre_client() { [[ "$1" == utils ]]; }
fetch_kernel_package() { echo 'A healthy resident target must not wait for the kmod' >&2; exit 1; }
reconcile_and_wait() {
  [[ "$(loaded_lustre_version)" == "$(wanted_module_version)" && ! -e "$client_dir/activation-incomplete" ]]
  [[ "$(cat "$ROOT/actions")" == $'unload\nload\nhealth\nhealth' ]]
  exit 0
}
run_loader
exit 1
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
[[ -f "$ROOT/state/activation-incomplete" ]] || exit 0
[[ "$1" == --locked && -f "$ROOT/state/activation-incomplete" && ! -e /proc/self/fd/9 ]]
flock -sn "$ROOT/state/lustre-client.lock" cat /dev/null
rc=0; flock -xn -E 75 "$ROOT/state/lustre-client.lock" cat /dev/null || rc=$?
[[ "$rc" == 75 ]]
echo verified-locks >>"$ROOT/actions"
PROBE
# Run the probe and its lock checks in a real child. Inject only the deadline result.
timeout() {
  if [[ "${4:-}" == "$client_probe" && -e "$ROOT/expire-probe" && -e "$client_dir/activation-incomplete" ]]; then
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
