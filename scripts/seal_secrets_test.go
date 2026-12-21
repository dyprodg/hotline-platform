package scripts

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nkeys"
)

var sealedServices = []string{"simulator", "event-gateway", "kpi-service"}

// sealer stands in for the cluster: a sealing key pair made for one test.
type sealer struct{ cert, key, out string }

func newSealer(t *testing.T) *sealer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := &sealer{cert: filepath.Join(dir, "cert.pem"), key: filepath.Join(dir, "key.pem"), out: filepath.Join(dir, "sealed")}
	for file, block := range map[string]*pem.Block{
		s.cert: {Type: "CERTIFICATE", Bytes: der},
		s.key:  {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)},
	} {
		if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

type seeds map[string]nkeys.KeyPair

func newSeeds(t *testing.T) seeds {
	t.Helper()
	s := seeds{}
	for _, service := range sealedServices {
		kp, err := nkeys.CreateUser()
		if err != nil {
			t.Fatal(err)
		}
		s[service] = kp
	}
	return s
}

func (s seeds) seed(t *testing.T, service string) string {
	t.Helper()
	b, err := s[service].Seed()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (s seeds) public(t *testing.T, service string) string {
	t.Helper()
	p, err := s[service].PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (s seeds) env(t *testing.T) []string {
	t.Helper()
	var env []string
	for service := range s {
		env = append(env, "NATS_SEED_"+strings.ToUpper(strings.ReplaceAll(service, "-", "_"))+"="+s.seed(t, service))
	}
	return env
}

func (s *sealer) run(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("./seal-secrets.sh", append([]string{"--cert", s.cert, "--out", s.out}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	return string(out), err
}

func (s *sealer) mustRun(t *testing.T, env []string, args ...string) {
	t.Helper()
	if _, err := s.run(t, env, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *sealer) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.out, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// unseal decrypts like the controller does.
func (s *sealer) unseal(t *testing.T, service string) (name, namespace, seed string) {
	t.Helper()
	cmd := exec.Command("./kubeseal.sh", "--recovery-unseal", "--recovery-private-key", s.key)
	cmd.Stdin = strings.NewReader(s.read(t, "nats-"+service+".sealed.yaml"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("unseal: %v: %s", err, stderr.String())
	}
	var secret struct {
		Metadata struct{ Name, Namespace string }
		Data     map[string][]byte
	}
	if err := json.Unmarshal(out, &secret); err != nil {
		t.Fatal(err)
	}
	return secret.Metadata.Name, secret.Metadata.Namespace, string(secret.Data["seed"])
}

func wantKeys(t *testing.T, file string, current, previous seeds) {
	t.Helper()
	for _, service := range sealedServices {
		want := service + ": [" + current.public(t, service)
		if previous != nil {
			want += ", " + previous.public(t, service)
		}
		if !strings.Contains(file, want+"]\n") {
			t.Errorf("public keys do not contain %q:\n%s", want, file)
		}
	}
}

// TestSealSecretsRotation runs a whole rotation: first seal, no change, new
// seeds, drop the previous keys.
func TestSealSecretsRotation(t *testing.T) {
	t.Parallel()
	s, first, second := newSealer(t), newSeeds(t), newSeeds(t)

	s.mustRun(t, first.env(t))
	wantKeys(t, s.read(t, "nats-public-keys.yaml"), first, nil)
	entries, err := os.ReadDir(s.out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(sealedServices)+1 {
		t.Errorf("%d files written, want one per service and the public keys", len(entries))
	}
	seedShape := regexp.MustCompile(`SU[A-Z2-7]{56}`)
	for _, e := range entries {
		if seedShape.MatchString(s.read(t, e.Name())) {
			t.Errorf("%s contains a seed", e.Name())
		}
	}
	name, namespace, seed := s.unseal(t, "simulator")
	if name != "hotline-nats-simulator" || namespace != "hotline" || seed != first.seed(t, "simulator") {
		t.Errorf("unsealed %s/%s does not hold the seed", namespace, name)
	}

	sealed := s.read(t, "nats-simulator.sealed.yaml")
	s.mustRun(t, first.env(t))
	if s.read(t, "nats-simulator.sealed.yaml") != sealed {
		t.Error("an unchanged seed was sealed again")
	}
	s.mustRun(t, first.env(t), "--reseal")
	if s.read(t, "nats-simulator.sealed.yaml") == sealed {
		t.Error("--reseal kept the old file")
	}

	s.mustRun(t, second.env(t))
	wantKeys(t, s.read(t, "nats-public-keys.yaml"), second, first)
	if _, _, seed := s.unseal(t, "kpi-service"); seed != second.seed(t, "kpi-service") {
		t.Error("the new seed was not sealed")
	}
	s.mustRun(t, second.env(t)) // must not lose the previous key
	wantKeys(t, s.read(t, "nats-public-keys.yaml"), second, first)

	s.mustRun(t, second.env(t), "--drop-previous")
	wantKeys(t, s.read(t, "nats-public-keys.yaml"), second, nil)
}

func TestSealSecretsRejects(t *testing.T) {
	t.Parallel()
	good := newSeeds(t)
	same := newSeeds(t)
	same["event-gateway"] = same["simulator"]
	account, err := nkeys.CreateAccount()
	if err != nil {
		t.Fatal(err)
	}
	wrongKind := newSeeds(t)
	wrongKind["kpi-service"] = account

	tests := []struct {
		name, want string
		env        []string
		noCert     bool
	}{
		{name: "no certificate", want: "addons.sh", env: good.env(t), noCert: true},
		{name: "no seeds", want: "NATS_SEED_SIMULATOR NATS_SEED_EVENT_GATEWAY NATS_SEED_KPI_SERVICE"},
		{name: "one seed missing", want: "NATS_SEED_KPI_SERVICE", env: append(good.env(t), "NATS_SEED_KPI_SERVICE=")},
		{name: "not a seed", want: "not valid", env: append(good.env(t), "NATS_SEED_SIMULATOR=hello")},
		{name: "account seed", want: "not valid", env: wrongKind.env(t)},
		{name: "two services share a seed", want: "same seed", env: same.env(t)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSealer(t)
			if tt.noCert {
				s.cert += ".missing"
			}
			out, err := s.run(t, tt.env)
			if err == nil {
				t.Error("expected an error")
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("message does not mention %q", tt.want)
			}
			if _, err := os.Stat(s.out); !os.IsNotExist(err) {
				t.Error("files were written despite the error")
			}
		})
	}
}
