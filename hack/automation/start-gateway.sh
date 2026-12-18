#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0

# start-gateway.sh: run the published OpenShell gateway of a core version on a
# local kind cluster with the Kubernetes compute driver, for the E2E lane.
#
# Usage: start-gateway.sh <core-version> [--state-dir <dir>]
#
# Core's release images carry only the Kubernetes compute driver; the Docker
# and Podman drivers live in ai-openshell/desktop. This creates the kind
# cluster "openshell-e2e", installs the Agent Sandbox CRDs and controller the
# Kubernetes driver needs, and installs core's published Helm chart
# (oci://quay.io/ai-openshell/charts/openshell) at the same version, which runs
# the gateway, supervisor and sandbox images of that version. The gateway
# serves plaintext gRPC through a NodePort that kind publishes on
# 127.0.0.1:8080, and accepts unauthenticated users. Then registers the
# gateway as "e2e" for the SDK in $XDG_CONFIG_HOME/openshell. Waits up to 15
# minutes for the chart of a fresh tag to be published.
#
# Needs docker, kind, kubectl and helm (mise installs the last three). Meant
# for throwaway CI hosts: it registers the gateway as the active one, and
# stop-gateway.sh deletes the kind cluster.
set -euo pipefail

chart=oci://quay.io/ai-openshell/charts/openshell
cluster=openshell-e2e
name=e2e
port=8080
node_port=30080
# The Agent Sandbox release core's own Kubernetes E2E installs.
agent_sandbox_version=${AGENT_SANDBOX_VERSION:-v1.0.3}

tag=
state=${OPENSHELL_E2E_STATE:-${RUNNER_TEMP:-/tmp}/openshell-e2e}
while [ $# -gt 0 ]; do
  case $1 in
  --state-dir) state=${2:?--state-dir needs a path}; shift 2 ;;
  -*) echo "usage: $0 <core-version> [--state-dir <dir>]" >&2; exit 2 ;;
  *) tag=$1; shift ;;
  esac
done
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-pre\.[0-9]+)?$ ]] || {
  echo "usage: $0 <core-version>   (vX.Y.Z or vX.Y.Z-pre.N)" >&2
  exit 2
}
semver=${tag#v}
mkdir -p "$state"
echo "$tag" >"$state/core-version"

# Core publishes the chart after tagging; a proposal can be faster than that.
for i in $(seq 1 15); do
  helm show chart "$chart" --version "$semver" >/dev/null 2>&1 && break
  if [ "$i" -eq 15 ]; then
    echo "ERROR: chart $chart:$semver not published yet, re-run later" >&2
    exit 1
  fi
  echo "Waiting for the chart $semver ($i/15) ..."
  sleep 60
done

if kind get clusters 2>/dev/null | grep -qx "$cluster"; then
  echo "ERROR: kind cluster $cluster already exists; run hack/automation/stop-gateway.sh first" >&2
  exit 1
fi
cat >"$state/kind.yaml" <<YAML
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: $node_port
        hostPort: $port
        listenAddress: 127.0.0.1
YAML
echo "Creating kind cluster $cluster ..."
kind create cluster --name "$cluster" --config "$state/kind.yaml" --kubeconfig "$state/kubeconfig" --wait 120s
export KUBECONFIG=$state/kubeconfig

echo "Installing Agent Sandbox $agent_sandbox_version ..."
kubectl apply -f "https://github.com/kubernetes-sigs/agent-sandbox/releases/download/$agent_sandbox_version/sandbox.yaml"
# Poll: `kubectl wait` fails on a CRD that has no status conditions yet.
for i in $(seq 1 60); do
  established=$(kubectl get crd/sandboxes.agents.x-k8s.io \
    -o 'jsonpath={.status.conditions[?(@.type=="Established")].status}' 2>/dev/null || true)
  [ "$established" != True ] || break
  if [ "$i" -eq 60 ]; then
    echo "ERROR: Agent Sandbox CRD not Established after 120 s" >&2
    exit 1
  fi
  sleep 2
done
kubectl -n agent-sandbox-system rollout status deployment/agent-sandbox-controller --timeout=300s

# Plaintext and unauthenticated, as in core's own Kubernetes E2E
# (deploy/helm/openshell/ci/values-skaffold.yaml), with the gateway Service on
# the NodePort that kind publishes. The PKI init job stays on: it also creates
# the supervisor JWT keys.
cat >"$state/values.yaml" <<YAML
server:
  disableTls: true
  telemetryEnabled: false
  auth:
    allowUnauthenticatedUsers: true
gatewayConfig:
  openshell.gateway.auth:
    allow_unauthenticated_users: true
service:
  type: NodePort
  nodePort: $node_port
YAML
echo "Installing chart $semver ..."
helm install openshell "$chart" --version "$semver" \
  --namespace openshell --create-namespace \
  --set fullnameOverride=openshell \
  --values "$state/values.yaml" \
  --wait --timeout 10m || {
  kubectl -n openshell get pods -o wide >&2 || true
  kubectl -n openshell logs -l app.kubernetes.io/name=openshell --all-containers --tail=80 >&2 || true
  exit 1
}

for i in $(seq 1 60); do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    break
  fi
  if [ "$i" -eq 60 ]; then
    echo "ERROR: gateway not reachable on 127.0.0.1:$port after 120 s" >&2
    exit 1
  fi
  sleep 2
done
echo "Gateway $semver ready on 127.0.0.1:$port."

config_home=${XDG_CONFIG_HOME:-$HOME/.config}
dir="$config_home/openshell/gateways/$name"
mkdir -p "$dir"
cat >"$dir/metadata.json" <<JSON
{
  "name": "$name",
  "gateway_endpoint": "http://127.0.0.1:$port",
  "is_remote": false,
  "gateway_port": $port,
  "auth_mode": "plaintext"
}
JSON
printf '%s' "$name" >"$config_home/openshell/active_gateway"
echo "Registered gateway '$name' in $config_home/openshell; run the suite with OPENSHELL_GATEWAY=$name."
