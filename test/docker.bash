#!/usr/bin/env bash
# Starts the runner pod that the chart renders, without its runner, on a throwaway kind cluster. A container
# that a job starts has to run inside the pod's control group, or the job's limits do not hold for it.
set -euo pipefail
cd "$(dirname "$0")/.."

HELM=${HELM:-helm}
CLUSTER=${CLUSTER:-errand-e2e-docker}
export KUBECONFIG=$PWD/bin/$CLUSTER.kubeconfig
for tool in docker kind kubectl jq; do
  command -v "$tool" >/dev/null || { echo "missing $tool: install it, then run 'make e2e' again" >&2; exit 1; }
done

cleanup() {
  status=$?
  if ((status != 0)); then
    kubectl describe pod docker || true
    kubectl logs docker -c dind --tail=40 || true
  fi
  kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

mkdir -p bin
kind create cluster --name "$CLUSTER" --wait 120s
kubectl apply --server-side -f <("$HELM" show crds charts/errand) >/dev/null
"$HELM" template errand charts/errand --show-only templates/runners.yaml -f <(cat <<'YAML'
github: { configUrl: https://github.com/my-org, secret: unused }
telemetry: { enabled: false }
runners:
  - label: x64
    maxRunners: 1
    resources:
      limits: { cpu: 2, memory: 1Gi }
YAML
) |
  kubectl create --dry-run=client -o json -f - |
  jq 'select(.kind == "AutoscalingRunnerSet") | .spec.template.spec | del(.serviceAccountName)
    | .initContainers |= map(select(.name == "dind"))
    | .containers = [{name: "job", image: .initContainers[0].image, command: ["sleep", "600"]}]
    | {apiVersion: "v1", kind: "Pod", metadata: {name: "docker"}, spec: .}' |
  kubectl create -f -
kubectl wait --for=condition=Ready pod/docker --timeout=180s

kubectl exec -i docker -c dind -- sh -s <<'IN'
set -eu
tar -C / -cf - bin lib usr/lib 2>/dev/null | docker import - files >/dev/null
docker run -d --name service files sleep 600 >/dev/null
own="$(sed -n 's/^0:://p' /proc/1/cgroup)"
service="$(sed -n 's/^0:://p' "/proc/$(docker inspect -f '{{.State.Pid}}' service)/cgroup")"
echo "the Docker container: ${own}"
echo "a container of a job: ${service}"
case "${service}" in "${own%/*}"/*) ;; *) echo "it is outside the pod" >&2; exit 1 ;; esac
weight() { cat "/sys/fs/cgroup$1/cpu.weight"; }
[ "$(weight "${own}")" = "$(weight "${service%/*}")" ] ||
  { echo "the pod's containers have weight $(weight "${own}"), those of the job $(weight "${service%/*}")" >&2; exit 1; }
IN
echo "docker test passed"
