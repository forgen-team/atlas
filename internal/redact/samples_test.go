package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The regression set of design §8.2 ("표본 200개, 누락 0"): testdata/samples/pos
// files hold fake secrets and personal data that must all be masked,
// samples/neg holds look-alikes that must stay as they are. Regenerate with
// `go run testdata/gen_samples.go` (from this directory).

// The files hold placeholders instead of real token prefixes, so no whole token
// shape sits in the repo for secret scanners to block; readSample puts the real
// prefixes back (built by concatenation for the same reason). Keep in step with
// shield in gen_samples.go.
var unshield = strings.NewReplacer(
	"{{AWS_KEY_PREFIX}}", "AK"+"IA",
	"{{SLACK_BOT_PREFIX}}", "xox"+"b-",
	"{{GITHUB_PAT_PREFIX}}", "gh"+"p_",
	"{{ANTHROPIC_KEY_PREFIX}}", "sk-"+"ant-",
	"{{SLACK_WEBHOOK_PREFIX}}", "hooks.slack"+".com/services/",
	"{{PRIVATE_KEY_BEGIN}}", "-----BEGIN RSA "+"PRIVATE KEY-----",
	"{{PRIVATE_KEY_END}}", "-----END RSA "+"PRIVATE KEY-----",
)

func readSample(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return []byte(unshield.Replace(string(b))), nil
}

type sampleItem struct{ Kind, Value string }
type sampleEntry struct {
	Items []sampleItem
	Keep  []string
}

func TestSamplesPositiveNoMiss(t *testing.T) {
	raw, err := readSample("testdata/samples/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]sampleEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest) < 200 {
		t.Fatalf("only %d positive samples, want >= 200", len(manifest))
	}
	missed := 0
	for name, e := range manifest {
		data, err := readSample(filepath.Join("testdata/samples", name))
		if err != nil {
			t.Fatal(err)
		}
		out, _, _ := Text(string(data))
		for _, it := range e.Items {
			if strings.Contains(out, it.Value) || !strings.Contains(out, "«SECRET:"+it.Kind+"»") && !strings.Contains(out, "«PII:"+it.Kind+"»") {
				missed++
				t.Errorf("%s: %s not masked", name, it.Kind)
			}
		}
		for _, k := range e.Keep {
			if !strings.Contains(out, k) {
				t.Errorf("%s: look-alike %q was masked", name, k)
			}
		}
		// The send-time pass over the original text must mask the same values.
		sent, _, err := Outbound(string(data), Denylist{})
		if err != nil || sent != out {
			t.Errorf("%s: Outbound differs from Text (err=%v)", name, err)
		}
	}
	t.Logf("positive samples: %d files, missed %d", len(manifest), missed)
}

func TestSamplesNegativeNoFalsePositive(t *testing.T) {
	files, err := filepath.Glob("testdata/samples/neg/*")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 100 {
		t.Fatalf("only %d negative samples, want >= 100", len(files))
	}
	for _, f := range files {
		data, err := readSample(f)
		if err != nil {
			t.Fatal(err)
		}
		if out, n, kinds := Text(string(data)); n != 0 || out != string(data) {
			t.Errorf("%s: masked %d (%v)", f, n, kinds)
		}
	}
	t.Logf("negative samples: %d files", len(files))
}
