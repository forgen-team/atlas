package redact

import (
	"strings"
	"testing"
)

func TestExcludedPath(t *testing.T) {
	cases := map[string]string{
		".env":                          ReasonEnvFile,
		"apps/api/.env.production":      ReasonEnvFile,
		"cert/server.pem":               ReasonCertDir,
		"keys/id.key":                   ReasonKeyFile,
		"config/credentials.json":       ReasonCredential,
		"secrets.yaml":                  ReasonSecrets,
		"web/node_modules/a/index.js":   ReasonDeps,
		"dist/app.js":                   ReasonBuild,
		"public/logo.png":               ReasonBinary,
		"static/vendor.min.js":          ReasonMinified,
		"src/app.js.map":                ReasonMinified,
		"src/main.ts":                   "",
		"src/env.ts":                    "",
		"docs/certificate-guide.md":     "",
		"src/components/Distance.vue":   "",
		"src/credentialsForm/index.vue": "",
		// code named after what it handles is code: the controller, the service
		"packages/cli/src/credentials/credentials.controller.ts": "",
		"src/credentials-finder.service.ts":                      "",
		"app/secrets_manager.py":                                 "",
		"config/credentials.ts":                                  ReasonCredential,
		"config/secrets.js":                                      ReasonSecrets,
		"config/credentials.prod.json":                           ReasonCredential,
		"docs/credentials.md":                                    ReasonCredential,
	}
	for p, want := range cases {
		got, excluded := ExcludedPath(p)
		if got != want || excluded != (want != "") {
			t.Errorf("ExcludedPath(%q) = %q,%v want %q", p, got, excluded, want)
		}
	}
}

func TestExcludedSizeAndContent(t *testing.T) {
	if r, ok := ExcludedSize(MaxFileSize + 1); !ok || r != ReasonTooLarge {
		t.Error("over 1MB must be excluded")
	}
	if _, ok := ExcludedSize(MaxFileSize); ok {
		t.Error("exactly 1MB is kept")
	}
	if r, _ := ExcludedContent([]byte("abc\x00def")); r != ReasonBinary {
		t.Errorf("NUL byte: %q", r)
	}
	if r, _ := ExcludedContent([]byte(strings.Repeat("a", 5000))); r != ReasonMinified {
		t.Errorf("one long line: %q", r)
	}
	if _, ok := ExcludedContent([]byte(strings.Repeat("let a = 1;\n", 500))); ok {
		t.Error("normal code must be kept")
	}
}

// Fake secrets are built by concatenation so scanners do not flag this file.
func TestTextMasksSecrets(t *testing.T) {
	cases := []struct{ in, kind string }{
		{"key = " + "AKIA" + "ABCDEFGHIJKLMNOP", "aws_access_key"},
		{"x " + "xoxb-" + "1234567890-abcdefghij", "slack_token"},
		{"url: https://hooks.slack.com/services/" + "T000/B000/abcdefghijklmnopqrstuvwx", "slack_webhook"},
		{"t=" + "ghp_" + strings.Repeat("a1", 18), "github_token"},
		{"k " + "sk-ant-" + "api03-abcdefghijklmnopqrstuvwxyz", "anthropic_key"},
		{"Authorization: Bearer " + "eyJ" + "hbGciOiJIUzI1NiJ9.eyJ" + "zdWIiOiIxMjM0NSJ9.abcdefghijklmn", "jwt"},
		{"-----BEGIN RSA " + "PRIVATE KEY-----\nMIIabc\n-----END RSA " + "PRIVATE KEY-----", "private_key"},
		{`const dbPassword = "` + `hunter2hunter2"`, "assigned_secret"},
		{`{"client_secret": "` + `abcd1234efgh"}`, "assigned_secret"},
		{"DB_PASSWORD=" + "s3cr3tvalue", "assigned_secret"},
		{"export API_TOKEN=" + "abcdef123456", "assigned_secret"},
	}
	for _, c := range cases {
		out, n, kinds := Text(c.in)
		if n != 1 || len(kinds) != 1 || kinds[0] != c.kind || !strings.Contains(out, Mask(c.kind)) {
			t.Errorf("Text(%q) = %q n=%d kinds=%v, want one %s", c.in, out, n, kinds, c.kind)
		}
	}
}

func TestTextLeavesCodeAlone(t *testing.T) {
	for _, in := range []string{
		`password: string;`,
		`const token = getToken();`,
		`token = request.form['token']`,
		`DB_PASSWORD=${DB_PASSWORD}`,
		`password: process.env.DB_PASSWORD,`,
		`passwordLabel: "비밀번호 입력",`,
		`if (password === "") return`,
		`API_KEY=your_api_key_here`,
		`type="password"`,
		`"jsonwebtoken": "^9.0.2",`,
		`"micromark-util-subtokenize": "2.0.1",`,
		`"js-tokens": "workspace:*",`,
		`token_use: 'access',`,
		`tokenType: "Bearer"`,
	} {
		if out, n, _ := Text(in); n != 0 || out != in {
			t.Errorf("Text(%q) masked %d: %q", in, n, out)
		}
	}
}
