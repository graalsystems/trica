package kubernetes

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// storageLinks deduces which storage an application sits on
// (options.links_storage): a volume claim, its StorageClass, the provisioner
// of the class (the CSI driver), and the application the operator says serves
// one of the two. The subject is the instance of the workload that mounts the
// claim, else the workload.
func (x *builder) storageLinks() {
	if len(x.cfg.linksStorage) == 0 {
		return
	}
	provisioners := map[string]string{}
	for _, c := range x.snap.classes {
		provisioners[c.Name] = c.Provisioner
	}
	mounts := x.claimMounts()
	for _, c := range x.snap.claims {
		class := ""
		if c.Spec.StorageClassName != nil {
			class = *c.Spec.StorageClassName
		}
		if class == "" {
			continue
		}
		provisioner := provisioners[class]
		app, ok := x.cfg.linksStorage[class]
		if !ok && provisioner != "" {
			app = x.cfg.linksStorage[provisioner]
		}
		if app == "" {
			continue
		}
		reason := "StorageClass " + class
		if provisioner != "" {
			reason += " (" + provisioner + ")"
		}
		for w := range mounts[c.Namespace+"/"+c.Name] {
			subject := x.workloadInstance[w]
			if subject == "" {
				subject = w
			}
			x.rely(subject, app, evidenceStorage, "high", reason)
		}
	}
}

// claimMounts maps a claim ("namespace/name") to the workloads that use it:
// those whose pods or template mount it, and the StatefulSet whose claim
// templates made it. Jobs are left out: a run-once is not something that
// relies on anything for long.
func (x *builder) claimMounts() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	add := func(ns, claim, workload string) {
		key := ns + "/" + claim
		if out[key] == nil {
			out[key] = map[string]bool{}
		}
		out[key][workload] = true
	}
	volumes := func(ns, workload string, vs []corev1.Volume) {
		for _, v := range vs {
			if v.PersistentVolumeClaim != nil {
				add(ns, v.PersistentVolumeClaim.ClaimName, workload)
			}
		}
	}
	for _, p := range x.snap.pods {
		if w, ok := x.podWorkload["pod/"+p.Namespace+"/"+p.Name]; ok && !finished(p) && !strings.Contains(w, "/job/") {
			volumes(p.Namespace, w, p.Spec.Volumes)
		}
	}
	for _, d := range x.snap.deployments {
		volumes(d.Namespace, workloadRef("deployment", d.Namespace, d.Name), d.Spec.Template.Spec.Volumes)
	}
	for _, d := range x.snap.daemonsets {
		volumes(d.Namespace, workloadRef("daemonset", d.Namespace, d.Name), d.Spec.Template.Spec.Volumes)
	}
	for _, c := range x.snap.cronjobs {
		volumes(c.Namespace, workloadRef("cronjob", c.Namespace, c.Name), c.Spec.JobTemplate.Spec.Template.Spec.Volumes)
	}
	for _, s := range x.snap.statefulsets {
		w := workloadRef("statefulset", s.Namespace, s.Name)
		volumes(s.Namespace, w, s.Spec.Template.Spec.Volumes)
		for _, t := range s.Spec.VolumeClaimTemplates {
			// The claim of the replica n is <template>-<statefulset>-<n>.
			prefix := t.Name + "-" + s.Name + "-"
			for _, c := range x.snap.claims {
				if n, ok := strings.CutPrefix(c.Name, prefix); ok && c.Namespace == s.Namespace && ordinal(n) {
					add(s.Namespace, c.Name, w)
				}
			}
		}
	}
	return out
}

func ordinal(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
