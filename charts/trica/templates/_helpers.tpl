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
{{- $http := deepCopy (default (dict) $cfg.http) -}}
{{- $_ := set $http "addr" (printf ":%v" .Values.service.port) -}}
{{- $_ := set $cfg "http" $http -}}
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

{{/*
The remote collector has its own name label, so that neither the Service nor
the NetworkPolicy of the server selects its pod.
*/}}
{{- define "trica.remoteCollector.fullname" -}}
{{- printf "%s-remote-collector" (include "trica.fullname" . | trunc 45 | trimSuffix "-") -}}
{{- end -}}

{{- define "trica.remoteCollector.selectorLabels" -}}
app.kubernetes.io/name: {{ include "trica.name" . }}-remote-collector
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "trica.remoteCollector.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "trica.remoteCollector.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "trica.remoteCollector.serviceAccountName" -}}
{{- $sa := .Values.remoteCollector.serviceAccount -}}
{{- if $sa.create -}}
{{- default (include "trica.remoteCollector.fullname" .) $sa.name -}}
{{- else -}}
{{- default "default" $sa.name -}}
{{- end -}}
{{- end -}}

{{/*
The read-only rights of an in-cluster kubernetes collector, shared by the
server's collectors and the remote collector so that they cannot drift.
Arguments: name, serviceAccount, namespace, labels, argocd, argocdNamespace.
*/}}
{{- define "trica.collectorRBAC" -}}
# Read-only: what the in-cluster kubernetes collector lists, nothing else. No
# Secrets, no ConfigMaps, no write verb (collectors never write).
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: {{ .name }}
  labels:
    {{- .labels | nindent 4 }}
rules:
  - apiGroups: [""]
    resources: [nodes, namespaces, pods, services]
    verbs: [get, list, watch]
  - apiGroups: [apps]
    resources: [deployments, statefulsets, daemonsets, replicasets]
    verbs: [get, list, watch]
  - apiGroups: [batch]
    resources: [jobs, cronjobs]
    verbs: [get, list, watch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses]
    verbs: [get, list, watch]
  - apiGroups: [kubevirt.io]
    resources: [virtualmachineinstances]
    verbs: [get, list, watch]
  {{- if .storage }}
  # The collector's option links_storage: which storage an application sits on.
  - apiGroups: [""]
    resources: [persistentvolumeclaims]
    verbs: [get, list, watch]
  - apiGroups: [storage.k8s.io]
    resources: [storageclasses]
    verbs: [get, list, watch]
  {{- end }}
  {{- if .nginx }}
  # The collector's option endpoints_nginx: the hosts the ingress serves.
  - apiGroups: [k8s.nginx.org]
    resources: [virtualservers]
    verbs: [get, list, watch]
  {{- end }}
  {{- if .networkPolicies }}
  # The collector's option links_network_policies: what the egress rules allow.
  - apiGroups: [networking.k8s.io]
    resources: [networkpolicies]
    verbs: [get, list, watch]
  {{- end }}
  {{- if .cilium }}
  # The collector's option links_cilium: the FQDNs and CIDRs egress may reach.
  - apiGroups: [cilium.io]
    resources: [ciliumnetworkpolicies]
    verbs: [get, list, watch]
  {{- end }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: {{ .name }}
  labels:
    {{- .labels | nindent 4 }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: {{ .name }}
subjects:
  - kind: ServiceAccount
    name: {{ .serviceAccount }}
    namespace: {{ .namespace }}
{{- if .argocd }}
---
# Argo CD Applications (the collector's option argocd), in the namespace Argo CD
# keeps them in and nowhere else. Applications only: not the cluster Secrets
# where Argo CD keeps the credentials of its clusters, not its repositories.
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{ .name }}-argocd
  namespace: {{ .argocdNamespace }}
  labels:
    {{- .labels | nindent 4 }}
rules:
  - apiGroups: [argoproj.io]
    resources: [applications]
    verbs: [get, list, watch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{ .name }}-argocd
  namespace: {{ .argocdNamespace }}
  labels:
    {{- .labels | nindent 4 }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{ .name }}-argocd
subjects:
  - kind: ServiceAccount
    name: {{ .serviceAccount }}
    namespace: {{ .namespace }}
{{- end }}
{{- end -}}
