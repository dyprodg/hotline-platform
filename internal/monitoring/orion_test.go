package monitoring

// Tests for the lean in-cluster Prometheus in deploy/orion/monitoring/: its
// ConfigMap carries exactly deploy/monitoring/{prometheus,alerts}.yaml, both
// pass promtool (also with the 5 s scrape interval of the k3d test), and the
// manifests keep their hardening. Regenerate the ConfigMap and the checksum
// after changing a rule or the scrape config:
//
//	go test ./internal/monitoring/ -run TestRulesShippedToTheInClusterPrometheus -update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	orionDir       = "../../deploy/orion/monitoring/"
	configPath     = "../../deploy/monitoring/prometheus.yaml"
	configMapPath  = orionDir + "30-configmap.yaml"
	deploymentPath = orionDir + "40-prometheus.yaml"
	monitoringSh   = "../../deploy/orion/monitoring.sh"
	argoApp        = "../../deploy/orion/argocd-monitoring.yaml"

	pinnedImage = "quay.io/prometheus/prometheus:v3.17.0@sha256:6f3b8b7ead4fb2d146b89503b5d244ee51dfa58316badee0fabbbca78c141438"
	// The line monitoring.sh --scrape-interval replaces in the ConfigMap.
	scrapeLine = "      scrape_interval: 30s"
)

var update = flag.Bool("update", false, "rewrite the generated ConfigMap and checksum in deploy/orion/monitoring/")

// configMap renders 30-configmap.yaml from the two source files.
func configMap(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString(`# Generated from deploy/monitoring/prometheus.yaml and alerts.yaml. Do not
# edit: change the sources and run
#   go test ./internal/monitoring/ -run TestRulesShippedToTheInClusterPrometheus -update
apiVersion: v1
kind: ConfigMap
metadata:
  name: prometheus-config
  namespace: monitoring
  labels:
    app.kubernetes.io/name: prometheus
    app.kubernetes.io/part-of: hotline-monitoring
data:
`)
	for _, f := range []struct{ key, path string }{{"alerts.yaml", rulesPath}, {"prometheus.yaml", configPath}} {
		src, err := os.ReadFile(f.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(src, []byte("\n")) || bytes.HasSuffix(src, []byte("\n\n")) {
			t.Fatalf("%s must end with exactly one newline to survive a YAML block scalar", f.path)
		}
		fmt.Fprintf(&b, "  %s: |\n", f.key)
		for line := range strings.SplitSeq(strings.TrimSuffix(string(src), "\n"), "\n") {
			if strings.TrimRight(line, " \t") != line {
				t.Fatalf("%s: trailing whitespace in %q", f.path, line)
			}
			if line == "" {
				b.WriteString("\n")
				continue
			}
			b.WriteString("    " + line + "\n")
		}
	}
	return b.Bytes()
}

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var checksumLine = regexp.MustCompile(`(?m)^(\s+hotline/config-sha256: )[0-9a-f]{64}$`)

// TestRulesShippedToTheInClusterPrometheus keeps the ConfigMap byte for byte
// in step with deploy/monitoring/ and the pod's checksum annotation in step
// with the ConfigMap.
func TestRulesShippedToTheInClusterPrometheus(t *testing.T) {
	want := configMap(t)
	deployment, err := os.ReadFile(deploymentPath)
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(configMapPath, want, 0o644); err != nil {
			t.Fatal(err)
		}
		if !checksumLine.Match(deployment) {
			t.Fatalf("%s has no hotline/config-sha256 annotation", deploymentPath)
		}
		deployment = checksumLine.ReplaceAll(deployment, []byte("${1}"+checksum(want)))
		if err := os.WriteFile(deploymentPath, deployment, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(configMapPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date: go test ./internal/monitoring/ -run %s -update", configMapPath, t.Name())
	}

	// Decoded, the ConfigMap holds exactly the source files.
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(got, &cm); err != nil {
		t.Fatal(err)
	}
	for key, path := range map[string]string{"alerts.yaml": rulesPath, "prometheus.yaml": configPath} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if cm.Data[key] != string(src) {
			t.Errorf("ConfigMap key %s differs from %s", key, path)
		}
	}
	if len(cm.Data) != 2 {
		t.Errorf("ConfigMap keys: %v", cm.Data)
	}

	m := checksumLine.FindSubmatch(deployment)
	if m == nil || !strings.HasSuffix(string(m[0]), checksum(got)) {
		t.Errorf("%s: hotline/config-sha256 is not the ConfigMap's checksum %s: run with -update", deploymentPath, checksum(got))
	}

	// monitoring.sh --scrape-interval rewrites exactly this one line.
	if n := strings.Count(string(got), "\n"+scrapeLine+"\n"); n != 1 {
		t.Errorf("%q occurs %d times in the ConfigMap, monitoring.sh expects it once", scrapeLine, n)
	}
	sh, err := os.ReadFile(monitoringSh)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sh), strings.TrimSpace(scrapeLine)) {
		t.Errorf("monitoring.sh does not rewrite %q", strings.TrimSpace(scrapeLine))
	}
}

// TestRulesLoadInTheInClusterPrometheus runs promtool check config on the
// configuration as deployed, and with the k3d test's 5 s scrape interval.
func TestRulesLoadInTheInClusterPrometheus(t *testing.T) {
	tool := findPromtool(t)
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	b, err := os.ReadFile(configMapPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, &cm); err != nil {
		t.Fatal(err)
	}
	for name, interval := range map[string]string{"as deployed": "30s", "k3d": "5s"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			config := strings.Replace(cm.Data["prometheus.yaml"], strings.TrimSpace(scrapeLine), "scrape_interval: "+interval, 1)
			if !strings.Contains(config, "scrape_interval: "+interval+"\n") {
				t.Fatalf("no scrape_interval %s", interval)
			}
			for file, body := range map[string]string{"prometheus.yaml": config, "alerts.yaml": cm.Data["alerts.yaml"]} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out, err := exec.Command(tool, "check", "config", filepath.Join(dir, "prometheus.yaml")).CombinedOutput()
			if err != nil {
				t.Fatalf("promtool check config: %v\n%s", err, out)
			}
			if !bytes.Contains(out, []byte("alerts.yaml")) {
				t.Errorf("the rules were not checked with the config:\n%s", out)
			}
		})
	}
}

// TestMonitoringShRendersTheManifests runs monitoring.sh --print, which needs
// no cluster: as is it prints the files unchanged, and the k3d test's
// overrides change exactly the image and the scrape interval.
func TestMonitoringShRendersTheManifests(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	run := func(args ...string) (string, error) {
		out, err := exec.Command(bash, append([]string{monitoringSh, "--print"}, args...)...).CombinedOutput()
		return string(out), err
	}

	plain, err := run()
	if err != nil {
		t.Fatalf("%v\n%s", err, plain)
	}
	files, _ := filepath.Glob(orionDir + "[0-9][0-9]-*.yaml")
	var want []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, string(b))
	}
	if plain != strings.Join(want, "---\n") {
		t.Error("monitoring.sh --print does not print the manifests unchanged")
	}

	ci, err := run("--image", "hotline-e2e/prometheus:pinned", "--scrape-interval", "5s")
	if err != nil {
		t.Fatalf("%v\n%s", err, ci)
	}
	for _, s := range []string{"\n          image: hotline-e2e/prometheus:pinned\n", "\n      scrape_interval: 5s\n", "-scrape-5s\n"} {
		if !strings.Contains(ci, s) {
			t.Errorf("override output lacks %q", s)
		}
	}
	if strings.Contains(ci, pinnedImage) || strings.Contains(ci, "scrape_interval: 30s") {
		t.Error("an override left the original in place")
	}
	if changed := lineDiff(plain, ci); changed != 3 {
		t.Errorf("the overrides changed %d lines, want 3 (image, interval, checksum)", changed)
	}

	for _, bad := range [][]string{{"--image", "x y"}, {"--image", "a|b"}, {"--scrape-interval", "5"}, {"--scrape-interval", "0s"}, {"--bogus"}} {
		if out, err := run(bad...); err == nil {
			t.Errorf("monitoring.sh accepted %v:\n%s", bad, out)
		}
	}
}

func lineDiff(a, b string) int {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	if len(al) != len(bl) {
		return -1
	}
	n := 0
	for i := range al {
		if al[i] != bl[i] {
			n++
		}
	}
	return n
}

// manifests decodes every document in deploy/orion/monitoring/*.yaml.
func manifests(t *testing.T) []map[string]any {
	t.Helper()
	files, err := filepath.Glob(orionDir + "*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no manifests: %v", err)
	}
	var docs []map[string]any
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(b))
		for {
			var d map[string]any
			if err := dec.Decode(&d); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				t.Fatalf("%s: %v", f, err)
			}
			if d != nil {
				docs = append(docs, d)
			}
		}
	}
	return docs
}

// at walks a decoded document: at(d, "spec", "template", 0, "name").
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[k]
		case int:
			s, ok := v.([]any)
			if !ok || k >= len(s) {
				return nil
			}
			v = s[k]
		}
	}
	return v
}

func find(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		if d["kind"] == kind && at(d, "metadata", "name") == name {
			return d
		}
	}
	return nil
}

func TestInClusterPrometheusIsLocked(t *testing.T) {
	docs := manifests(t)
	kinds := map[string]int{}
	for _, d := range docs {
		kind, _ := d["kind"].(string)
		kinds[kind]++
		ns, _ := at(d, "metadata", "namespace").(string)
		switch {
		case kind == "Namespace":
		case kind == "Role" || kind == "RoleBinding":
			if ns != "hotline" {
				t.Errorf("%s %v in namespace %q, want hotline", kind, at(d, "metadata", "name"), ns)
			}
		case ns != "monitoring":
			t.Errorf("%s %v in namespace %q, want monitoring", kind, at(d, "metadata", "name"), ns)
		}
	}
	for _, k := range []string{"ClusterRole", "ClusterRoleBinding", "Ingress", "PersistentVolumeClaim", "Secret"} {
		if kinds[k] > 0 {
			t.Errorf("a %s has no place here", k)
		}
	}

	// RBAC: read pods in "hotline", nothing more.
	role := find(docs, "Role", "prometheus-discovery")
	if fmt.Sprint(at(role, "rules")) != "[map[apiGroups:[] resources:[pods] verbs:[get list watch]]]" {
		t.Errorf("Role rules: %v", at(role, "rules"))
	}
	binding := find(docs, "RoleBinding", "prometheus-discovery")
	if fmt.Sprint(at(binding, "roleRef")) != "map[apiGroup:rbac.authorization.k8s.io kind:Role name:prometheus-discovery]" ||
		fmt.Sprint(at(binding, "subjects")) != "[map[kind:ServiceAccount name:prometheus namespace:monitoring]]" {
		t.Errorf("RoleBinding: %v %v", at(binding, "roleRef"), at(binding, "subjects"))
	}
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), "namespaces:\n          names: [hotline]\n") {
		t.Error("service discovery must be limited to the namespace hotline, which the Role covers")
	}

	// Network policies: ingress only; default deny; 9090 only from
	// wallboard-api pods in "hotline", both selectors in one entry.
	deny := find(docs, "NetworkPolicy", "default-deny")
	if fmt.Sprint(at(deny, "spec")) != "map[podSelector:map[] policyTypes:[Ingress]]" {
		t.Errorf("default-deny: %v", at(deny, "spec"))
	}
	allow := find(docs, "NetworkPolicy", "prometheus-from-wallboard-api")
	if fmt.Sprint(at(allow, "spec", "policyTypes")) != "[Ingress]" || at(allow, "spec", "egress") != nil {
		t.Errorf("policy types: %v", at(allow, "spec", "policyTypes"))
	}
	ingress, _ := at(allow, "spec", "ingress").([]any)
	from, _ := at(allow, "spec", "ingress", 0, "from").([]any)
	if len(ingress) != 1 || len(from) != 1 ||
		fmt.Sprint(at(from[0], "namespaceSelector")) != "map[matchLabels:map[kubernetes.io/metadata.name:hotline]]" ||
		fmt.Sprint(at(from[0], "podSelector")) != "map[matchLabels:map[app.kubernetes.io/name:wallboard-api]]" ||
		fmt.Sprint(at(allow, "spec", "ingress", 0, "ports")) != "[map[port:9090 protocol:TCP]]" {
		t.Errorf("ingress: %v", at(allow, "spec", "ingress"))
	}
	for _, d := range docs {
		if d["kind"] == "NetworkPolicy" && (strings.Contains(fmt.Sprint(at(d, "spec", "policyTypes")), "Egress") || at(d, "spec", "egress") != nil) {
			t.Errorf("%v has egress rules", at(d, "metadata", "name"))
		}
	}

	// Deployment: one pod, pinned, unprivileged, bounded.
	dep := find(docs, "Deployment", "prometheus")
	pod := at(dep, "spec", "template", "spec")
	c := at(pod, "containers", 0)
	for _, check := range []struct {
		what string
		got  any
		want string
	}{
		{"replicas", at(dep, "spec", "replicas"), "1"},
		{"strategy", at(dep, "spec", "strategy", "type"), "Recreate"},
		{"service account", at(pod, "serviceAccountName"), "prometheus"},
		{"pod security", at(pod, "securityContext"), "map[fsGroup:65534 runAsGroup:65534 runAsNonRoot:true runAsUser:65534 seccompProfile:map[type:RuntimeDefault]]"},
		{"containers", len(at(pod, "containers").([]any)), "1"},
		{"image", at(c, "image"), pinnedImage},
		{"container security", at(c, "securityContext"), "map[allowPrivilegeEscalation:false capabilities:map[drop:[ALL]] readOnlyRootFilesystem:true]"},
		{"resources", at(c, "resources"), "map[limits:map[memory:384Mi] requests:map[cpu:50m memory:128Mi]]"},
		{"ports", at(c, "ports"), "[map[containerPort:9090 name:http]]"},
		{"tsdb volume", at(pod, "volumes", 1), "map[emptyDir:map[sizeLimit:600Mi] name:data]"},
	} {
		if got := fmt.Sprint(check.got); got != check.want {
			t.Errorf("%s: %s, want %s", check.what, got, check.want)
		}
	}
	args := fmt.Sprint(at(c, "args"))
	for _, want := range []string{"--storage.tsdb.retention.size=400MB", "--storage.tsdb.retention.time=7d", "--config.file=/etc/prometheus/prometheus.yaml"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %s: %s", want, args)
		}
	}
	for _, never := range []string{"--web.enable-lifecycle", "--web.enable-admin-api", "--web.enable-remote-write-receiver"} {
		if strings.Contains(args, never) {
			t.Errorf("args enable %s", never)
		}
	}

	// Service: ClusterIP, port 9090 only.
	svc := find(docs, "Service", "prometheus")
	if at(svc, "spec", "type") != "ClusterIP" || fmt.Sprint(at(svc, "spec", "ports")) != "[map[name:http port:9090 protocol:TCP targetPort:http]]" {
		t.Errorf("service: %v", at(svc, "spec"))
	}

	// The Argo CD application is prepared for the owner, not applied.
	app, err := os.ReadFile(argoApp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), "path: deploy/orion/monitoring") || !strings.Contains(string(app), "owner") {
		t.Errorf("%s: wrong path or no note about the owner's approval", argoApp)
	}
}
