// Package scripts tests the shell scripts that change files in the repository.
package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var (
	oldDigest = "sha256:" + strings.Repeat("0", 64)
	digestA   = "sha256:" + strings.Repeat("a", 64)
	digestB   = "sha256:" + strings.Repeat("b", 64)
	digestC   = "sha256:" + strings.Repeat("c", 64)
)

// The decoys (same service names outside image.digest, a second "digest" key)
// must survive every run.
var values = `# Header comment.
ingress:
  enabled: true # keep me
image:
  # Written by the release.
  digest:
    # The producer.
    simulator: ` + oldDigest + ` # why

    kpi-service: ` + oldDigest + `
  tag: ""
other:
  digest:
    simulator: ` + oldDigest + `
simulator: {speed: 1}
`

// withCRM lists crm-service as well, the way values-orion.yaml will once the
// first release has published its image.
var withCRM = strings.Replace(values, "    kpi-service: "+oldDigest+"\n",
	"    kpi-service: "+oldDigest+"\n    crm-service: "+oldDigest+"\n", 1)

func metadata(services ...string) string {
	entries := []string{
		`"buildx.build.warnings": []`,
		`"hotline-sim": {"image.name": "ghcr.io/o/r/hotline-sim:v1", "containerimage.digest": "` + oldDigest + `"}`,
	}
	for i, s := range services {
		entries = append(entries, `"`+s+`": {"image.name": "ghcr.io/o/r/`+s+`:v1,ghcr.io/o/r/`+s+`:latest", "containerimage.digest": "`+
			[]string{digestA, digestB, digestC}[i]+`"}`)
	}
	return "{" + strings.Join(entries, ",") + "}"
}

func bump(t *testing.T, content, stdin string, args ...string) (string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./bump-digests.sh", append([]string{"--values", file}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	t.Logf("%s", out.String())
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(got), runErr
}

func TestBumpDigests(t *testing.T) {
	first := func(s, from, to string) string { return strings.Replace(s, from, to, 1) }
	simulator := first(values, "simulator: "+oldDigest, "simulator: "+digestA)
	both := first(simulator, "kpi-service: "+oldDigest, "kpi-service: "+digestB)
	all := first(first(first(withCRM, "simulator: "+oldDigest, "simulator: "+digestA),
		"kpi-service: "+oldDigest, "kpi-service: "+digestB), "crm-service: "+oldDigest, "crm-service: "+digestC)

	tests := []struct {
		name, in, stdin string
		args            []string
		want            string
	}{
		{"metadata", values, metadata("simulator", "kpi-service"), []string{"--metadata", "-"}, both},
		{"same digests again", both, metadata("simulator", "kpi-service"), []string{"--metadata", "-"}, both},
		{"pairs", values, "", []string{"kpi-service=" + digestB, "simulator=" + digestA}, both},
		{"subset as pair with full image name", values, "", []string{"ghcr.io/o/r/simulator:v1=" + digestA}, simulator},
		// A release publishes crm-service before the server deploys it.
		{"image not deployed yet", values, metadata("simulator", "kpi-service", "crm-service"), []string{"--metadata", "-"}, both},
		{"crm-service once listed", withCRM, metadata("simulator", "kpi-service", "crm-service"), []string{"--metadata", "-"}, all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bump(t, tt.in, tt.stdin, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestBumpDigestsRejects(t *testing.T) {
	noList := "image:\n  tag: dev\n"
	tests := []struct {
		name, in, stdin string
		args            []string
	}{
		{"no input", values, "", nil},
		{"deployed service missing in metadata", values, metadata("simulator"), []string{"--metadata", "-"}},
		{"listed crm-service missing in metadata", withCRM, metadata("simulator", "kpi-service"), []string{"--metadata", "-"}},
		{"broken metadata", values, "{", []string{"--metadata", "-"}},
		{"metadata without digests", values, "{}", []string{"--metadata", "-"}},
		{"unknown service", values, "", []string{"simulator=" + digestA, "nope=" + digestB}},
		{"service given twice", values, "", []string{"simulator=" + digestA, "simulator=" + digestB}},
		{"short digest", values, "", []string{"simulator=sha256:abc"}},
		{"tag instead of digest", values, "", []string{"simulator=v1"}},
		{"values without a digest list", noList, "", []string{"simulator=" + digestA}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bump(t, tt.in, tt.stdin, tt.args...)
			if err == nil {
				t.Error("expected an error")
			}
			if got != tt.in {
				t.Errorf("file changed despite the error:\n%s", got)
			}
		})
	}
}

// The release workflow depends on the real values file having this shape.
func TestBumpDigestsRealValues(t *testing.T) {
	content, err := os.ReadFile("../deploy/helm/hotline-platform/values-orion.yaml")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{}
	for _, s := range []string{"simulator", "event-gateway", "kpi-service", "wallboard-api", "crm-service"} {
		args = append(args, s+"="+digestA)
	}
	got, err := bump(t, string(content), "", args...)
	if err != nil {
		t.Fatal(err)
	}
	before, after := strings.Split(string(content), "\n"), strings.Split(got, "\n")
	if len(before) != len(after) {
		t.Fatalf("line count changed from %d to %d", len(before), len(after))
	}
	if n := strings.Count(got, digestA); n != len(args) {
		t.Errorf("%d digests written, want %d", n, len(args))
	}
	for i := range before {
		if before[i] != after[i] && !strings.HasSuffix(after[i], digestA) {
			t.Errorf("unrelated line %d changed: %q -> %q", i+1, before[i], after[i])
		}
	}
}

// crm-service is pinned on the demo server exactly when it is deployed there:
// enabled without a digest fails the CI digest check, a digest without
// enabled is dead weight that the strict bump still demands.
func TestOrionPinsCRMServiceOnlyWhenEnabled(t *testing.T) {
	content, err := os.ReadFile("../deploy/helm/hotline-platform/values-orion.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Image struct {
			Digest map[string]string `yaml:"digest"`
		} `yaml:"image"`
		CRMService struct {
			Enabled      bool `yaml:"enabled"`
			PublicWrites bool `yaml:"publicWrites"`
		} `yaml:"crmService"`
	}
	if err := yaml.Unmarshal(content, &v); err != nil {
		t.Fatal(err)
	}
	if _, pinned := v.Image.Digest["crm-service"]; pinned != v.CRMService.Enabled {
		t.Errorf("crmService.enabled = %t but crm-service pinned = %t", v.CRMService.Enabled, pinned)
	}
	if v.CRMService.PublicWrites {
		t.Error("the demo server must not allow anonymous writes to the CRM")
	}
}
