{{/*
Chart name, truncated to the 63-char DNS label limit.
*/}}
{{- define "anonde.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Fully qualified app name. Release name is reused as-is when it already
contains the chart name.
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
True when a value is unset: missing, null or "". Chart values use ""
as the "automatic" sentinel because Helm can drop null keys.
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
Effective ANONDE_MAX_CONCURRENT_REQUESTS. "" = docs/DEPLOYMENT.md
"HTTP concurrency budget": 16 for patterns, ceil(1.5 x pool) for ner.
0 = unlimited.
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
{{- $n := int $c }}
{{- if lt $n 0 }}
{{- fail (printf "config.maxConcurrentRequests must be >= 0, got %d" $n) }}
{{- end }}
{{- $n }}
{{- end }}
{{- end }}

{{/*
Request body cap in bytes (server default 10 MiB).
*/}}
{{- define "anonde.maxContentBytes" -}}
{{- $b := .Values.config.maxContentBytes }}
{{- if eq (include "anonde.isAuto" $b) "true" }}
{{- 10485760 }}
{{- else }}
{{- int64 $b }}
{{- end }}
{{- end }}

{{/*
Container resources. User values win; otherwise sized from
docs/DEPLOYMENT.md (see the "resources" comment in values.yaml).
*/}}
{{- define "anonde.resources" -}}
{{- if .Values.resources }}
{{- toYaml .Values.resources }}
{{- else if eq (include "anonde.variant" .) "ner" }}
{{- $pool := int (include "anonde.poolSize" .) }}
{{- /* 500 MB per BASE instance + 500 MB overhead + 300 MB OCR langs (6 x ~50 MB) */}}
{{- $mib := add (mul 500 $pool) 500 300 }}
{{- if eq (include "anonde.pdfEnabled" .) "true" }}
{{- /* YOLOS signature detector, ~500 MB resident */}}
{{- $mib = add $mib 500 }}
{{- end }}
{{- $bodyMiB := div (add (int64 (include "anonde.maxContentBytes" .)) 1048575) 1048576 }}
{{- $mib = add $mib (mul (int (include "anonde.maxConcurrentRequests" .)) $bodyMiB) }}
{{- /* 4/3 headroom: the documented "2 GB VM for a 1.5 GB peak" */}}
{{- $mib = div (mul $mib 4) 3 }}
requests:
  cpu: "1"
  memory: {{ printf "%dMi" (int64 $mib) }}
limits:
  memory: {{ printf "%dMi" (int64 $mib) }}
{{- else }}
requests:
  cpu: 250m
  memory: 256Mi
limits:
  memory: 512Mi
{{- end }}
{{- end }}

{{- define "anonde.startupFailureThreshold" -}}
{{- $f := .Values.probes.startup.failureThreshold }}
{{- if eq (include "anonde.isAuto" $f) "true" }}
{{- ternary 132 12 (eq (include "anonde.variant" .) "ner") }}
{{- else }}
{{- int $f }}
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
{{- if and (not .Values.recognizersConfig.existingConfigMap) (not .Values.recognizersConfig.content) }}
{{- fail "recognizersConfig.enabled needs recognizersConfig.content or recognizersConfig.existingConfigMap" }}
{{- end }}
{{- if not .Values.recognizersConfig.key }}
{{- fail "recognizersConfig.key must not be empty" }}
{{- end }}
{{- end }}
{{- if not (has (toString .Values.probes.liveness.type) (list "tcp" "http")) }}
{{- fail (printf "probes.liveness.type must be \"tcp\" or \"http\", got %q" (toString .Values.probes.liveness.type)) }}
{{- end }}
{{- $_ := include "anonde.pdfEnabled" . }}
{{- $_ = include "anonde.maxConcurrentRequests" . }}
{{- $_ = include "anonde.poolSize" . }}
{{- end }}
