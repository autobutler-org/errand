#!/usr/bin/env bash
# Installs the chart on a throwaway kind cluster and checks that every query in
# test/queries.txt returns data and that nothing unbounded or private is exported.
set -euo pipefail
cd "$(dirname "$0")/.."

HELM=${HELM:-helm}
CLUSTER=${CLUSTER:-errand-e2e}
export KUBECONFIG=$PWD/bin/$CLUSTER.kubeconfig
for tool in docker kind kubectl jq; do
  command -v "$tool" >/dev/null || { echo "missing $tool: install it, then run 'make e2e' again" >&2; exit 1; }
done

work=$(mktemp -d)
cleanup() {
  status=$?
  if ((status != 0)); then
    kubectl -n errand get pods -o wide || true
    kubectl -n errand logs deploy/errand-collector --tail=40 || true
  fi
  kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

mkdir -p bin
kind create cluster --name "$CLUSTER" --wait 120s
kubectl create namespace errand
kubectl -n errand apply -f test/fixtures.yaml
# No runners: a real scale set would call GitHub with a key this test does not have.
"$HELM" install errand charts/errand -n errand --wait --timeout 4m \
  --set telemetry.clusterName=e2e --set telemetry.environment=test \
  --set telemetry.otlp.endpoint=http://prometheus:9090/api/v1/otlp
kubectl -n errand wait --for=condition=Ready pod/prometheus pod/errand-x64-listener --timeout=180s

prom() { # prom <path> [name=value]
  kubectl get --raw "/api/v1/namespaces/errand/services/prometheus:9090/proxy/api/v1/$1?$(jq -rn --arg v "${2#*=}" --arg k "${2%%=*}" '$k + "=" + ($v | @uri)')"
}

# rate() needs two samples, 30 s apart.
missing=1
for _ in $(seq 24); do
  missing=0
  : >"$work/report"
  while IFS='|' read -r signal question query; do
    [[ $signal == \#* || -z $signal ]] && continue
    n=$(prom query "query=$query" | jq '[.data.result[] | select(.value[1] != "NaN")] | length')
    printf '%s  %s|%s\n' "$n" "$signal" "$question" >>"$work/report"
    ((n > 0)) || missing=$((missing + 1))
  done < <(sed 's/ | /|/g' test/queries.txt)
  ((missing == 0)) && break
  sleep 5
done
echo "series returned by each query:"
cat "$work/report"
((missing == 0)) || { echo "$missing queries returned nothing" >&2; exit 1; }

prom series 'match[]={__name__=~".+",job="errand"}' >"$work/series"
echo "$(jq '.data | length' "$work/series") series exported"
bad=$(jq -r '[.data[] | keys[]] | unique - ["__name__","component","deployment_environment_name","instance","job","job_result","k8s_cluster_name","le","node","organization","phase","quantile","repository","scale_set","service_version","cicd_worker_state"] | join(" ")' "$work/series")
[[ -z $bad ]] || { echo "unexpected labels: $bad" >&2; exit 1; }
if grep -oE 'LEAK|-runner-[a-z0-9]+' "$work/series"; then echo "a job name, branch or pod name was exported" >&2; exit 1; fi
prom query 'query=target_info' | jq -e '.data.result[0].metric | .job == "errand" and .k8s_cluster_name == "e2e" and .deployment_environment_name == "test"' >/dev/null
prom query 'query=errand_runner_pods{phase="pending"}' | jq -e '[.data.result[] | [.metric.scale_set, .value[1]]] | sort == [["errand-x64", "1"], ["errand-x64-quark-full", "1"], ["errand-x64-runner", "1"]]' >/dev/null
prom query 'query=cicd_worker_count' | jq -e '[.data.result[].metric.cicd_worker_state] | sort == ["available", "busy"]' >/dev/null

# One batch can arrive while later ones are rejected, so wait for several from
# every source, then make sure the collector dropped nothing.
steady='count(count_over_time(up{job="errand"}[10m]) >= 4) == 3 and on() count(count_over_time(node_memory_working_set_bytes[10m]) >= 4) and on() count(count_over_time(k8s_node_allocatable_cpu[10m]) >= 4)'
for _ in $(seq 36); do
  n=$(prom query "query=$steady" | jq '.data.result | length')
  ((n > 0)) && break
  sleep 5
done
if kubectl -n errand logs deploy/errand-collector | grep -E 'Dropping data|dropped_items'; then
  echo "the collector dropped data; the lines above say why" >&2
  exit 1
fi
((n > 0)) || { echo "a source stopped sending data" >&2; exit 1; }
echo "telemetry test passed"
