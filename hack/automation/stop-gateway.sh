#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0

# stop-gateway.sh: stop the E2E gateway started by start-gateway.sh, save its
# logs, delete the kind cluster, and remove the "e2e" gateway registration
# (and the active-gateway pointer when it still names "e2e").
#
# Usage: stop-gateway.sh [--state-dir <dir>]
#
# Writes <state-dir>/gateway.log. Safe to run when nothing is running. Runs
# every cleanup step even when one fails, then exits nonzero if any failed.
set -uo pipefail

cluster=openshell-e2e
state=${OPENSHELL_E2E_STATE:-${RUNNER_TEMP:-/tmp}/openshell-e2e}
[ "${1:-}" != --state-dir ] || state=${2:?--state-dir needs a path}

failed=0
fail() { echo "stop-gateway: $*" >&2; failed=1; }

if kind get clusters 2>/dev/null | grep -qx "$cluster"; then
  mkdir -p "$state"
  export KUBECONFIG=$state/kubeconfig
  kind get kubeconfig --name "$cluster" >"$KUBECONFIG" 2>/dev/null || true
  # Diagnostics only: a namespace may not exist when start-gateway.sh failed early.
  {
    echo "=== pods ==="
    kubectl get pods -A -o wide
    echo "=== events (openshell) ==="
    kubectl -n openshell get events --sort-by=.lastTimestamp
    for ns in openshell agent-sandbox-system; do
      for pod in $(kubectl -n "$ns" get pods -o name); do
        echo "=== $ns/$pod ==="
        kubectl -n "$ns" logs "$pod" --all-containers --timestamps
      done
    done
  } >"$state/gateway.log" 2>&1
  echo "Gateway log: $state/gateway.log"
  kind delete cluster --name "$cluster" >/dev/null 2>&1 || fail "could not delete kind cluster $cluster"
else
  echo "No kind cluster $cluster."
fi

config_home=${XDG_CONFIG_HOME:-$HOME/.config}
rm -rf "$config_home/openshell/gateways/e2e" || fail "could not remove the e2e gateway registration"
if [ "$(cat "$config_home/openshell/active_gateway" 2>/dev/null)" = e2e ]; then
  rm -f "$config_home/openshell/active_gateway" || fail "could not remove the active-gateway pointer"
fi

if [ "$failed" -ne 0 ]; then
  echo "Gateway cleanup failed; the kind cluster may still be running." >&2
  exit 1
fi
echo "Gateway stopped."
