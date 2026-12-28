{{/*
Chart name, truncated to the 63-char DNS label limit.
*/}}
{{- define "anonde.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Fully qualified app name; the release name alone when it contains the chart name.
*/}}
{{- define "anonde.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "anonde.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Selector labels. Immutable on a Deployment, so nothing that can change
between upgrades (variant, version) goes here.
*/}}
{{- define "anonde.selectorLabels" -}}
app.kubernetes.io/name: {{ include "anonde.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "anonde.labels" -}}
helm.sh/chart: {{ include "anonde.chart" . }}
{{ include "anonde.selectorLabels" . }}
app.kubernetes.io/version: {{ include "anonde.imageTag" . | trunc 63 | trimSuffix "-" | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Pod template labels. No helm.sh/chart: a chart-only release would roll
every pod and empty the in-memory vaults.
*/}}
{{- define "anonde.podLabels" -}}
{{ include "anonde.selectorLabels" . }}
app.kubernetes.io/version: {{ include "anonde.imageTag" . | trunc 63 | trimSuffix "-" | quote }}
{{- end }}

{{- define "anonde.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "anonde.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Validated variant: "patterns" or "ner".
*/}}
{{- define "anonde.variant" -}}
{{- $v := toString (.Values.variant | default "patterns") }}
{{- if not (has $v (list "patterns" "ner")) }}
{{- fail (printf "variant must be \"patterns\" or \"ner\", got %q" $v) }}
{{- end }}
{{- $v }}
{{- end }}

{{- define "anonde.imageTag" -}}
{{- .Values.image.tag | default .Chart.AppVersion | toString }}
{{- end }}

{{- define "anonde.image" -}}
{{- $variant := include "anonde.variant" . }}
{{- $repo := get .Values.image.repositories $variant }}
{{- if not $repo }}
{{- fail (printf "image.repositories.%s is empty" $variant) }}
{{- end }}
{{- if .Values.image.digest }}
{{- printf "%s@%s" $repo .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" $repo (include "anonde.imageTag" .) }}
{{- end }}
{{- end }}

{{/*
GLiNER pool size, >= 1.
*/}}
{{- define "anonde.poolSize" -}}
{{- $p := int (.Values.gliner.poolSize | default 1) }}
{{- if lt $p 1 }}
{{- fail (printf "gliner.poolSize must be >= 1, got %d" $p) }}
{{- end }}
{{- $p }}
{{- end }}

{{/*
True when a value is unset: missing, null or "". "" is the "automatic"
sentinel because Helm can drop null keys.
*/}}
{{- define "anonde.isAuto" -}}
{{- or (kindIs "invalid" .) (eq (toString .) "") }}
{{- end }}

{{/*
Effective PDF endpoint switch, "true" or "false". "" follows the
image default: on in the NER image, off in the patterns image.
*/}}
{{- define "anonde.pdfEnabled" -}}
{{- $variant := include "anonde.variant" . }}
{{- $pdf := .Values.pdf.enabled }}
{{- if eq (include "anonde.isAuto" $pdf) "true" }}
{{- eq $variant "ner" }}
{{- else if kindIs "bool" $pdf }}
{{- if and $pdf (eq $variant "patterns") }}
{{- fail "pdf.enabled=true needs variant=ner: the patterns image has no signature model, pdftoppm or tesseract, and the server exits at boot" }}
{{- end }}
{{- $pdf }}
{{- else }}
{{- fail (printf "pdf.enabled must be true, false or \"\" (automatic), got %v" $pdf) }}
{{- end }}
{{- end }}

{{/*
Non-negative integer from (list "<name>" <value>). Anything else (e.g. "10Mi")
fails the render, since 0 means "no limit" to the server.
*/}}
{{- define "anonde.uint" -}}
{{- $name := index . 0 }}
{{- $v := index . 1 }}
{{- if kindIs "string" $v }}
{{- if not (regexMatch "^[0-9]+$" $v) }}
{{- fail (printf "%s must be a non-negative integer, got %q" $name $v) }}
{{- end }}
{{- $v }}
{{- else if or (kindIs "float64" $v) (kindIs "int" $v) (kindIs "int64" $v) }}
{{- if or (lt (float64 $v) 0.0) (ne (float64 $v) (floor $v)) }}
{{- fail (printf "%s must be a non-negative integer, got %v" $name $v) }}
{{- end }}
{{- int64 $v }}
{{- else }}
{{- fail (printf "%s must be a non-negative integer, got %v" $name $v) }}
{{- end }}
{{- end }}

{{/*
Effective ANONDE_MAX_CONCURRENT_REQUESTS. "" = 16 for patterns, ceil(1.5 x pool)
for ner (docs/DEPLOYMENT.md). 0 = unlimited.
*/}}
{{- define "anonde.maxConcurrentRequests" -}}
{{- $c := .Values.config.maxConcurrentRequests }}
{{- if eq (include "anonde.isAuto" $c) "true" }}
{{- if eq (include "anonde.variant" .) "ner" }}
{{- $pool := int (include "anonde.poolSize" .) }}
{{- add (div (mul 3 $pool) 2) (mod (mul 3 $pool) 2) }}
{{- else }}
{{- 16 }}
{{- end }}
{{- else }}
{{- include "anonde.uint" (list "config.maxConcurrentRequests" $c) }}
{{- end }}
{{- end }}

{{/*
Effective MAX_CONTENT_BYTES. "" = 1 MiB for patterns, 10 MiB for ner (PDFs
need the room). 0 = no body cap.
*/}}
{{- define "anonde.maxContentBytes" -}}
{{- $b := .Values.config.maxContentBytes }}
{{- if eq (include "anonde.isAuto" $b) "true" }}
{{- ternary 10485760 1048576 (eq (include "anonde.variant" .) "ner") }}
{{- else }}
{{- include "anonde.uint" (list "config.maxContentBytes" $b) }}
{{- end }}
{{- end }}

{{/*
Go-heap budget in MiB for in-flight requests: about 40x the body size for
one request plus 20x per further concurrent one (PII-dense bodies, 0.2.0
patterns image). Only used when the chart plans memory.
*/}}
{{- define "anonde.requestBudgetMiB" -}}
{{- $cap := int64 (include "anonde.maxConcurrentRequests" .) }}
{{- $body := int64 (include "anonde.maxContentBytes" .) }}
{{- if or (lt $cap 1) (lt $body 1) }}
{{- fail "automatic memory needs config.maxConcurrentRequests >= 1 and config.maxContentBytes >= 1: with no cap the chart cannot bound memory. Set resources.limits.memory (and GOMEMLIMIT via extraEnv) yourself to run uncapped" }}
{{- end }}
{{- $bodyMiB := div (add $body 1048575) 1048576 }}
{{- $mib := add 64 (mul $bodyMiB (add 40 (mul 20 (sub $cap 1)))) }}
{{- if .Values.persistence.enabled }}
{{- /* bbolt write transactions and its LRU cache cost more per request */}}
{{- $mib = div (mul $mib 3) 2 }}
{{- end }}
{{- $mib }}
{{- end }}

{{/*
Memory reserved for vault and store entries (the in-memory store is
unbounded; a TTL only expires old entries) and the bbolt cache.
*/}}
{{- define "anonde.retainedMiB" -}}
{{- $r := .Values.retainedMemoryMiB }}
{{- if eq (include "anonde.isAuto" $r) "true" }}
{{- ternary 512 256 (eq (include "anonde.variant" .) "ner") }}
{{- else }}
{{- include "anonde.uint" (list "retainedMemoryMiB" $r) }}
{{- end }}
{{- end }}

{{/*
GOMEMLIMIT in MiB: in-flight budget + retained reserve + Go runtime and
analyzer state (32 patterns, 256 ner). ONNX memory is outside the Go heap.
*/}}
{{- define "anonde.goMemLimitMiB" -}}
{{- $base := ternary 256 32 (eq (include "anonde.variant" .) "ner") }}
{{- add (int64 (include "anonde.requestBudgetMiB" .)) (int64 (include "anonde.retainedMiB" .)) $base }}
{{- end }}

{{/*
Container memory limit in MiB (request = limit): GOMEMLIMIT x 10/9, at
least 512Mi for patterns. ner adds native memory (0.2.0 FP32 image):
900 per pool instance; with PDF on, 840 (YOLOS + tesseract), 1100 ONNX
arena and 550 per further concurrent PDF.
*/}}
{{- define "anonde.memoryLimitMiB" -}}
{{- $mib := div (mul (int64 (include "anonde.goMemLimitMiB" .)) 10) 9 }}
{{- if eq (include "anonde.variant" .) "ner" }}
{{- $mib = add $mib (mul 900 (int64 (include "anonde.poolSize" .))) }}
{{- if eq (include "anonde.pdfEnabled" .) "true" }}
{{- $cap := int64 (include "anonde.maxConcurrentRequests" .) }}
{{- $mib = add $mib 840 1100 (mul 550 (sub $cap 1)) }}
{{- end }}
{{- $mib }}
{{- else }}
{{- max 512 $mib }}
{{- end }}
{{- end }}

{{/*
"true" when the chart plans memory: resources sets no memory request
or limit of its own.
*/}}
{{- define "anonde.planMemory" -}}
{{- $r := .Values.resources | default dict }}
{{- not (or (dig "requests" "memory" "" $r) (dig "limits" "memory" "" $r)) }}
{{- end }}

{{/*
Container resources: the chart's plan with .Values.resources merged over it.
A memory request or limit there turns the memory plan (and GOMEMLIMIT) off.
No CPU limit: throttling stalls inference.
*/}}
{{- define "anonde.resources" -}}
{{- $plan := dict "requests" (dict "cpu" (ternary "1" "250m" (eq (include "anonde.variant" .) "ner"))) }}
{{- if eq (include "anonde.planMemory" .) "true" }}
{{- $mem := printf "%dMi" (int64 (include "anonde.memoryLimitMiB" .)) }}
{{- $_ := set $plan.requests "memory" $mem }}
{{- $_ = set $plan "limits" (dict "memory" $mem) }}
{{- end }}
{{- toYaml (mustMergeOverwrite $plan (deepCopy (.Values.resources | default dict))) }}
{{- end }}

{{- define "anonde.startupFailureThreshold" -}}
{{- $f := .Values.probes.startup.failureThreshold }}
{{- if eq (include "anonde.isAuto" $f) "true" }}
{{- ternary 132 12 (eq (include "anonde.variant" .) "ner") }}
{{- else }}
{{- include "anonde.uint" (list "probes.startup.failureThreshold" $f) }}
{{- end }}
{{- end }}

{{- define "anonde.affinityTimeoutSeconds" -}}
{{- $t := .Values.service.sessionAffinityTimeoutSeconds }}
{{- if eq (include "anonde.isAuto" $t) "true" }}
{{- 86400 }}
{{- else }}
{{- $n := int (include "anonde.uint" (list "service.sessionAffinityTimeoutSeconds" $t)) }}
{{- if or (lt $n 1) (gt $n 86400) }}
{{- fail (printf "service.sessionAffinityTimeoutSeconds must be between 1 and 86400, got %d" $n) }}
{{- end }}
{{- $n }}
{{- end }}
{{- end }}

{{/*
"true" when the preStop sleep is rendered: a positive preStopSleepSeconds
on Kubernetes 1.30+, where the sleep action exists.
*/}}
{{- define "anonde.preStopSleep" -}}
{{- $s := int (include "anonde.uint" (list "preStopSleepSeconds" .Values.preStopSleepSeconds)) }}
{{- and (gt $s 0) (semverCompare ">=1.30.0-0" .Capabilities.KubeVersion.Version) }}
{{- end }}

{{- define "anonde.terminationGracePeriodSeconds" -}}
{{- $s := int (include "anonde.uint" (list "preStopSleepSeconds" .Values.preStopSleepSeconds)) }}
{{- $g := .Values.terminationGracePeriodSeconds }}
{{- if eq (include "anonde.isAuto" $g) "true" }}
{{- add $s 30 }}
{{- else }}
{{- $n := int (include "anonde.uint" (list "terminationGracePeriodSeconds" $g)) }}
{{- if le $n $s }}
{{- fail (printf "terminationGracePeriodSeconds (%d) must be larger than preStopSleepSeconds (%d), or the kubelet ends the sleep early" $n $s) }}
{{- end }}
{{- $n }}
{{- end }}
{{- end }}

{{- define "anonde.recognizersConfigMapName" -}}
{{- .Values.recognizersConfig.existingConfigMap | default (printf "%s-recognizers" (include "anonde.fullname" .)) }}
{{- end }}

{{- define "anonde.pvcName" -}}
{{- .Values.persistence.existingClaim | default (printf "%s-data" (include "anonde.fullname" .)) }}
{{- end }}

{{- define "anonde.metricsEnabled" -}}
{{- or .Values.metrics.enabled .Values.metrics.serviceMonitor.enabled }}
{{- end }}

{{/*
Cross-field checks. Rendered (to nothing) by the Deployment so every
install and upgrade runs them.
*/}}
{{- define "anonde.validate" -}}
{{- $replicas := int .Values.replicaCount }}
{{- if lt $replicas 0 }}
{{- fail "replicaCount must be >= 0" }}
{{- end }}
{{- if .Values.persistence.enabled }}
{{- if gt $replicas 1 }}
{{- fail "persistence.enabled needs replicaCount <= 1: the bbolt vault is a single-writer file, a second pod cannot open it" }}
{{- end }}
{{- if and (not .Values.vault.encryptionKey.existingSecret) (not .Values.vault.allowPlaintext) }}
{{- fail "persistence.enabled stores the vault (original PII) on disk. Set vault.encryptionKey.existingSecret to a Secret holding ANONDE_VAULT_KEY (base64 32-byte key), or set vault.allowPlaintext=true to store it unencrypted" }}
{{- end }}
{{- end }}
{{- if .Values.recognizersConfig.enabled }}
{{- if not .Values.recognizersConfig.existingConfigMap }}
{{- if not (kindIs "string" (.Values.recognizersConfig.content | default "")) }}
{{- fail "recognizersConfig.content must be the YAML file as a string (content: |)" }}
{{- end }}
{{- $content := .Values.recognizersConfig.content | default "" }}
{{- /* The server exits at boot on a file with no YAML or no top-level version key. */}}
{{- if not (regexReplaceAll "(?m)#.*$" $content "" | trim) }}
{{- fail "recognizersConfig.enabled needs recognizersConfig.content (or recognizersConfig.existingConfigMap). An empty or comments-only file stops the server at boot; start from \"version: 1\" and see docs/CONFIG.md for the schema" }}
{{- end }}
{{- if not (regexMatch "(?m)^\\{?\\s*[\"']?version[\"']?\\s*:" $content) }}
{{- fail "recognizersConfig.content has no top-level \"version:\" key; the server requires \"version: 1\" (docs/CONFIG.md)" }}
{{- end }}
{{- end }}
{{- if not .Values.recognizersConfig.key }}
{{- fail "recognizersConfig.key must not be empty" }}
{{- end }}
{{- end }}
{{- if .Values.recognizersConfig.enabled }}
{{- $tag := include "anonde.imageTag" . }}
{{- if and (not .Values.image.digest) (regexMatch "^v?[0-9]+\\.[0-9]+(\\.[0-9]+)?$" $tag) }}
{{- if semverCompare "<=0.2.0" $tag }}
{{- fail (printf "recognizersConfig.enabled: image tag %s predates ANONDE_RECOGNIZERS_CONFIG support and would ignore the file. Set image.tag (or image.digest) to a release that supports it" $tag) }}
{{- end }}
{{- end }}
{{- end }}
{{- if and .Values.persistence.enabled .Values.strategy (ne (toString (get .Values.strategy "type")) "Recreate") }}
{{- fail "persistence.enabled needs strategy.type Recreate: the new pod cannot open the bbolt vault while the old one holds its lock" }}
{{- end }}
{{- $managed := dict "ANONDE_ADDR" "containerPort" "ANALYZER_BACKEND" "variant" "ANONDE_DATA_DIR" "nothing (the chart mounts /var/lib/anonde)" "STORE_BACKEND" "persistence.enabled" "ANONDE_VAULT_KEY" "vault.encryptionKey.existingSecret" "ANONDE_MAX_CONCURRENT_REQUESTS" "config.maxConcurrentRequests" "MAX_CONTENT_BYTES" "config.maxContentBytes" "ANONDE_VAULT_TTL" "config.vaultTTL" "ANONDE_STORE_TTL" "config.storeTTL" "ANONDE_PDF_ENABLED" "pdf.enabled" "GLINER_POOL_SIZE" "gliner.poolSize" "WARMUP_ON_START" "gliner.warmupOnStart" "METRICS_BIND" "metrics.enabled and metrics.port" "ANONDE_TELEMETRY" "telemetry.enabled" "ANONDE_OFFLINE" "telemetry.offline" "ANONDE_RECOGNIZERS_CONFIG" "recognizersConfig" }}
{{- if eq (include "anonde.planMemory" .) "true" }}
{{- $_ := set $managed "GOMEMLIMIT" "resources (a memory request or limit of your own turns the plan and GOMEMLIMIT off)" }}
{{- end }}
{{- range .Values.extraEnv }}
{{- $name := toString (and (kindIs "map" .) .name) }}
{{- if hasKey $managed $name }}
{{- fail (printf "extraEnv sets %s, which the chart sets itself; use %s instead" $name (get $managed $name)) }}
{{- end }}
{{- end }}
{{- if not (has (toString .Values.probes.liveness.type) (list "tcp" "http")) }}
{{- fail (printf "probes.liveness.type must be \"tcp\" or \"http\", got %q" (toString .Values.probes.liveness.type)) }}
{{- end }}
{{- $_ := include "anonde.pdfEnabled" . }}
{{- $_ = include "anonde.terminationGracePeriodSeconds" . }}
{{- $_ = include "anonde.maxConcurrentRequests" . }}
{{- $_ = include "anonde.maxContentBytes" . }}
{{- $_ = include "anonde.poolSize" . }}
{{- if eq (include "anonde.planMemory" .) "true" }}
{{- $_ = include "anonde.memoryLimitMiB" . }}
{{- end }}
{{- end }}
