{{- /*
What each listener exports. job_name, event_name and the workflow references are
free text or change per branch, so they are left out, and ARC's 45 histogram
buckets are cut to 12. 60 and 300 seconds are the queue objective's thresholds.
*/}}
{{- define "errand.listenerMetrics" -}}
counters:
  gha_started_jobs_total:
    labels: [repository, organization]
  gha_completed_jobs_total:
    labels: [repository, organization, job_result]
gauges:
  {{- range list "assigned_jobs" "running_jobs" "registered_runners" "busy_runners" "min_runners" "max_runners" "desired_runners" "idle_runners" }}
  gha_{{ . }}:
    labels: [name]
  {{- end }}
histograms:
  gha_job_startup_duration_seconds:
    labels: [repository, organization]
    buckets: [1, 5, 10, 30, 60, 120, 180, 300, 600, 1200, 1800, 3600]
  gha_job_execution_duration_seconds:
    labels: [repository, organization, job_result]
    buckets: [10, 30, 60, 120, 300, 600, 900, 1200, 1800, 2700, 3600, 7200]
{{- end }}
