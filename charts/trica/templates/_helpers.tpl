{{- define "trica.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "trica.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "trica.selectorLabels" -}}
app.kubernetes.io/name: {{ include "trica.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "trica.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "trica.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "trica.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "trica.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "trica.image" -}}
{{- if .Values.image.digest -}}
{{ .Values.image.repository }}@{{ .Values.image.digest }}
{{- else -}}
{{ .Values.image.repository }}:{{ default .Chart.AppVersion .Values.image.tag }}
{{- end -}}
{{- end -}}

{{- define "trica.config" -}}
{{- $cfg := deepCopy .Values.config -}}
{{- $_ := set $cfg "http" (dict "addr" (printf ":%v" .Values.service.port)) -}}
{{- $_ := set $cfg "database" (dict "url_file" "/var/run/secrets/trica/database-url") -}}
{{- if and .Values.portal.enabled (not .Values.portal.deployment.enabled) -}}
{{- $_ := set $cfg.http "portal_addr" (printf ":%v" .Values.portal.port) -}}
{{- end -}}
{{- if .Values.transport.enabled -}}
{{- $t := deepCopy (default (dict) $cfg.transport) -}}
{{- $_ := set $t "addr" (printf ":%v" .Values.transport.port) -}}
{{- $_ := set $t "ca_dir" "/var/lib/trica/ca" -}}
{{- $_ := set $t "hosts" .Values.transport.hosts -}}
{{- $_ := set $cfg "transport" $t -}}
{{- end -}}
{{- if .Values.collect.enabled -}}
{{- $_ := set $cfg "collect" (dict "targets_file" "/etc/trica/collect/targets.yaml") -}}
{{- end -}}
{{- if .Values.deviceTypes.existingClaim -}}
{{- $_ := set $cfg "devicetypes" (dict "extra_dir" "/etc/trica/devicetypes") -}}
{{- end -}}
{{- include "trica.setTheme" (dict "cfg" $cfg "Values" .Values) -}}
{{- if .Values.live.enabled -}}
{{- $_ := set $cfg "live" .Values.live.config -}}
{{- end -}}
{{- if .Values.schemaOverlays -}}
{{- $paths := list -}}
{{- range $name, $_ := .Values.schemaOverlays -}}
{{- $paths = append $paths (printf "/etc/trica/schema/%s" $name) -}}
{{- end -}}
{{- $_ := set $cfg "schema_overlays" $paths -}}
{{- end -}}
{{- toYaml $cfg -}}
{{- end -}}

{{- /* Writes theme.* into cfg.web.theme; renders nothing. */}}
{{- define "trica.setTheme" -}}
{{- $cfg := .cfg -}}
{{- if or .Values.theme.builtin .Values.theme.existingConfigMap .Values.theme.url -}}
{{- $w := deepCopy (default (dict) $cfg.web) -}}
{{- $th := dict -}}
{{- if .Values.theme.builtin -}}
{{- $_ := set $th "builtin" .Values.theme.builtin -}}
{{- else if .Values.theme.url -}}
{{- $_ := set $th "url" .Values.theme.url -}}
{{- $_ := set $th "sha256" .Values.theme.sha256 -}}
{{- else if .Values.theme.archiveKey -}}
{{- $_ := set $th "path" (printf "/etc/trica/theme/%s" .Values.theme.archiveKey) -}}
{{- else -}}
{{- $_ := set $th "path" "/etc/trica/theme" -}}
{{- end -}}
{{- if .Values.theme.locked -}}
{{- $_ := set $th "locked" true -}}
{{- end -}}
{{- $_ := set $w "theme" $th -}}
{{- $_ := set $cfg "web" $w -}}
{{- end -}}
{{- end -}}

{{- define "trica.portalName" -}}
{{- printf "%s-portal" (include "trica.name" . | trunc 56 | trimSuffix "-") -}}
{{- end -}}

{{- define "trica.portalFullname" -}}
{{- printf "%s-portal" (include "trica.fullname" . | trunc 56 | trimSuffix "-") -}}
{{- end -}}

{{- /* A name of its own: the Service, NetworkPolicy, ServiceMonitor and
disruption budget of the server must not select the portal's pods. */}}
{{- define "trica.portalSelectorLabels" -}}
app.kubernetes.io/name: {{ include "trica.portalName" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "trica.portalLabels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "trica.portalSelectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "trica.portalServiceAccountName" -}}
{{- $sa := .Values.portal.deployment.serviceAccount -}}
{{- if $sa.create -}}
{{- default (include "trica.portalFullname" .) $sa.name -}}
{{- else -}}
{{- default "default" $sa.name -}}
{{- end -}}
{{- end -}}

{{- /* The configuration of the portal role (ADR 0080). A list of what it takes,
never the server's configuration with parts removed: a block added to config
reaches the portal only if it is named here. */}}
{{- define "trica.portalConfig" -}}
{{- $src := deepCopy .Values.config -}}
{{- include "trica.setTheme" (dict "cfg" $src "Values" .Values) -}}
{{- $cfg := dict "role" "portal" "migrate_on_start" false -}}
{{- $_ := set $cfg "http" (dict "addr" (printf ":%v" .Values.service.port) "portal_addr" (printf ":%v" .Values.portal.port)) -}}
{{- $_ := set $cfg "database" (dict "url_file" "/var/run/secrets/trica/database-url") -}}
{{- range $key := list "log_level" "auth" "web" "audit" -}}
{{- if hasKey $src $key -}}
{{- $_ := set $cfg $key (get $src $key) -}}
{{- end -}}
{{- end -}}
{{- if hasKey $src "desk" -}}
{{- $desk := dict -}}
{{- range $key := list "definitions_dir" "public_url" "console_url" -}}
{{- if hasKey (default dict $src.desk) $key -}}
{{- $_ := set $desk $key (get $src.desk $key) -}}
{{- end -}}
{{- end -}}
{{- $_ := set $cfg "desk" $desk -}}
{{- end -}}
{{- if .Values.schemaOverlays -}}
{{- $paths := list -}}
{{- range $name, $_ := .Values.schemaOverlays -}}
{{- $paths = append $paths (printf "/etc/trica/schema/%s" $name) -}}
{{- end -}}
{{- $_ := set $cfg "schema_overlays" $paths -}}
{{- end -}}
{{- toYaml $cfg -}}
{{- end -}}
