{{- /*
Checks on one runner that values.schema.json cannot make, or would report by list
index only. Takes runner (the raw entry), merged (with defaults), label and seen
(labels so far).
*/}}
{{- define "errand.validateRunner" -}}
{{- $label := .label }}
{{- $known := list "label" "arch" "image" "dindImage" "resources" "minRunners" "maxRunners" "containerMode" "dockerHubMirror" "runnerGroup" "cache" "prepare" "pod" "container" "listener" }}
{{- range $key := keys .runner | sortAlpha }}
{{- if not (has $key $known) }}
{{- fail (printf "runner %s: unknown key %s. Use one of: %s" $label $key (join ", " $known)) }}
{{- end }}
{{- end }}
{{- if hasPrefix "errand-" $label }}
{{- fail (printf "label %s already starts with errand-; write %s, the chart adds the prefix" $label (trimPrefix "errand-" $label)) }}
{{- end }}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9]{0,36}[a-z0-9])?$" $label) }}
{{- fail (printf "runner %s: a label is at most 38 lowercase letters, digits and hyphens, and starts and ends with a letter or digit" $label) }}
{{- end }}
{{- if has $label .seen }}
{{- fail (printf "runner %s: two runners have this label; rename or remove one" $label) }}
{{- end }}
{{- if kindIs "invalid" .merged.maxRunners }}
{{- fail (printf "runner %s: set maxRunners to the number of jobs the nodes can hold" $label) }}
{{- end }}
{{- if gt (int .merged.minRunners) (int .merged.maxRunners) }}
{{- fail (printf "runner %s: minRunners %v is above maxRunners %v; lower one or raise the other" $label .merged.minRunners .merged.maxRunners) }}
{{- end }}
{{- if and .merged.prepare (empty (default dict .merged.pod).nodeSelector) }}
{{- fail (printf "runner %s: prepare needs a pod.nodeSelector, or its images go to every node of the cluster" $label) }}
{{- end }}
{{- $limits := default dict .merged.resources.limits }}
{{- range $name, $request := default dict .merged.resources.requests }}
{{- $limit := get $limits $name }}
{{- if $limit }}
{{- if gt (include "errand.quantity" $request | float64) (include "errand.quantity" $limit | float64) }}
{{- fail (printf "runner %s: the %s request %v is above its limit %v; lower the request or raise the limit" $label $name $request $limit) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{- /*
Keeps every other runner away from a trusted cache. The runner group decides who
can ask for the label. The nodes matter too, because a job with Docker is root on
its node and can write to any directory there. A runner counts as trusted only
when its own cache says so.
*/}}
{{- define "errand.validateTrust" -}}
{{- $runners := list }}
{{- range .Values.runners }}
{{- $r := mergeOverwrite (deepCopy $.Values.defaults) (deepCopy .) }}
{{- $nodes := mergeOverwrite (ternary (dict "kubernetes.io/arch" $r.arch) dict (not (empty $r.arch))) (default dict $r.pod.nodeSelector) }}
{{- $group := default $.Values.github.runnerGroup $r.runnerGroup | default "Default" | lower }}
{{- $runners = append $runners (dict "label" $r.label "trusted" (eq (dig "cache" "trust" "" $r) "trusted") "group" $group "nodes" $nodes) }}
{{- end }}
{{- range $main := $runners }}
{{- if $main.trusted }}
{{- if eq $main.group "default" }}
{{- fail (printf "runner %s: a trusted cache needs its own runnerGroup, limited to workflows pinned to main; the Default group is open to pull requests" $main.label) }}
{{- end }}
{{- range $other := $runners }}
{{- if not $other.trusted }}
{{- if eq $main.group $other.group }}
{{- fail (printf "runner %s: its cache is trusted, but runner %s shares its runner group %s; give one of them another runnerGroup" $main.label $other.label $main.group) }}
{{- end }}
{{- $apart := false }}
{{- range $key, $value := $main.nodes }}
{{- if and (hasKey $other.nodes $key) (ne (toString $value) (toString (get $other.nodes $key))) }}
{{- $apart = true }}
{{- end }}
{{- end }}
{{- if not $apart }}
{{- fail (printf "runner %s: its cache is trusted, but runner %s can run on the same nodes and take them over; give both a pod.nodeSelector with the same key and different values" $main.label $other.label) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{- /* A Kubernetes quantity as a plain number, so two can be compared. */}}
{{- define "errand.quantity" -}}
{{- $q := toString . }}
{{- $units := dict "" 1 "m" 0.001 "k" 1e3 "M" 1e6 "G" 1e9 "T" 1e12 "Ki" 1024 "Mi" 1048576 "Gi" 1073741824 "Ti" 1099511627776 }}
{{- $unit := regexFind "[A-Za-z]*$" $q }}
{{- if or (not (hasKey $units $unit)) (not (regexMatch "^[0-9]+(\\.[0-9]+)?[A-Za-z]*$" $q)) }}
{{- fail (printf "%s is not a quantity this chart can read; write it like 500m, 2 or 4Gi" $q) }}
{{- end }}
{{- mulf (trimSuffix $unit $q | float64) (get $units $unit) }}
{{- end }}
