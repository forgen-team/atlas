//go:build ignore

// gen_samples writes the redaction regression set: testdata/samples/pos (files
// holding fake secrets and fake personal data that must be masked) and
// testdata/samples/neg (look-alikes that must stay untouched), plus
// samples/manifest.json. Run from internal/redact:
//
//	go run testdata/gen_samples.go
//
// Every value is made up: sequential or zero tails, 0000 middles, example
// domains, BIN 4000/5100/3400 test cards, nonsense names (김가나). Secrets are
// built by concatenation so source scanners do not flag this file.
package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
)

const (
	posFiles = 260
	negFiles = 130
)

type item struct {
	Kind  string `json:"kind"`
	Value string `json:"value"` // must not survive masking
	line  string // one rendered line, format independent ({k} = key)
	key   string
}

type entry struct {
	Items []item   `json:"items"`
	Keep  []string `json:"keep,omitempty"` // must survive masking
}

var rng = rand.New(rand.NewPCG(14, 2026))

func pick[T any](xs []T) T { return xs[rng.IntN(len(xs))] }

func main() {
	root := "testdata/samples"
	for _, d := range []string{"pos", "neg"} {
		must(os.RemoveAll(filepath.Join(root, d)))
		must(os.MkdirAll(filepath.Join(root, d), 0o755))
	}
	manifest := map[string]entry{}
	for i := 0; i < posFiles; i++ {
		f := formats[i%len(formats)]
		e := entry{}
		for j := 0; j < 1+i%3; j++ { // 1-3 items; the first kind cycles so every kind is covered
			e.Items = append(e.Items, makeItem(kinds[(i+j*5)%len(kinds)], i+j))
		}
		noise := noiseLines[i%len(noiseLines)]
		e.Keep = []string{noise}
		name := fmt.Sprintf("pos/%03d.%s", i, f.ext)
		write(root, name, f.render(e.Items, noise))
		manifest[name] = e
	}
	for i := 0; i < negFiles; i++ {
		f := formats[(i*3)%len(formats)]
		var lines []string
		for j := 0; j < 1+i%3; j++ {
			lines = append(lines, negatives(i+j*11))
		}
		write(root, fmt.Sprintf("neg/%03d.%s", i, f.ext), f.renderPlain(lines))
	}
	b, err := json.MarshalIndent(manifest, "", " ")
	must(err)
	write(root, "manifest.json", string(b)+"\n")
}

// shield swaps each real token prefix for a placeholder before writing, so the
// sample files never hold a whole token shape that secret scanners (GitHub push
// protection) block. samples_test.go swaps them back when it reads the files;
// keep both tables in step.
var shield = strings.NewReplacer(
	"AK"+"IA", "{{AWS_KEY_PREFIX}}",
	"xox"+"b-", "{{SLACK_BOT_PREFIX}}",
	"gh"+"p_", "{{GITHUB_PAT_PREFIX}}",
	"sk-"+"ant-", "{{ANTHROPIC_KEY_PREFIX}}",
	"hooks.slack"+".com/services/", "{{SLACK_WEBHOOK_PREFIX}}",
	"-----BEGIN RSA "+"PRIVATE KEY-----", "{{PRIVATE_KEY_BEGIN}}",
	"-----END RSA "+"PRIVATE KEY-----", "{{PRIVATE_KEY_END}}",
)

func write(root, name, body string) {
	must(os.WriteFile(filepath.Join(root, name), []byte(shield.Replace(body)), 0o644))
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}

// ---- fake values ----

var kinds = []string{"rrn", "frn", "mobile", "phone", "email", "card", "health_ins", "name_birth",
	"aws_access_key", "slack_token", "github_token", "jwt", "private_key", "assigned_secret", "anthropic_key", "slack_webhook"}

// tails are the 6 digits after the gender digit.
var tails = []string{"234567", "345678", "111111", "222222", "300000", "000001", "299999", "567890"}

func fakeDate() (yy, mm, dd string, century int) {
	y := 1930 + rng.IntN(80) // 1930-2009
	return fmt.Sprintf("%02d", y%100), fmt.Sprintf("%02d", 1+rng.IntN(12)), fmt.Sprintf("%02d", 1+rng.IntN(28)), y / 100
}

func digits(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(byte('0' + rng.IntN(10)))
	}
	return b.String()
}

func luhnOK(d string) bool {
	sum := 0
	for i, alt := len(d)-1, false; i >= 0; i, alt = i-1, !alt {
		v := int(d[i] - '0')
		if alt {
			if v *= 2; v > 9 {
				v -= 9
			}
		}
		sum += v
	}
	return sum%10 == 0
}

func luhnComplete(prefix string, n int) string { // n total digits
	body := prefix + strings.Repeat("0", n-1-len(prefix))
	for c := 0; c < 10; c++ {
		if d := body + fmt.Sprint(c); luhnOK(d) {
			return d
		}
	}
	panic("unreachable")
}

func makeItem(kind string, n int) item {
	switch kind {
	case "rrn", "frn":
		yy, mm, dd, c := fakeDate()
		g := 1 + (c-19)*2 + rng.IntN(2) // 1,2 for 19xx, 3,4 for 20xx
		if kind == "frn" {
			g += 4
		}
		v := yy + mm + dd + "-" + fmt.Sprint(g) + pick(tails)
		keys := []string{"rrn", "주민등록번호", "residentNo", "jumin"}
		if kind == "frn" {
			keys = []string{"외국인등록번호", "foreignerRrn", "ssn"}
		}
		if rng.IntN(3) == 0 {
			v = strings.Replace(v, "-", "", 1)
		}
		return item{Kind: kind, Value: v, key: pick(keys), line: "{k}: {v}"}
	case "mobile":
		v := pick([]string{"010-0000-" + digits(4), "010-1234-" + digits(4), "010 0000 " + digits(4), "010" + "0000" + digits(4),
			"011-000-" + digits(4), "+82 10-0000-" + digits(4), "010.0000." + digits(4)})
		return item{Kind: kind, Value: v, key: pick([]string{"phone", "휴대전화", "mobile", "연락처", "tel"}), line: "{k}: {v}"}
	case "phone":
		v := pick([]string{"02-000-" + digits(4), "02-0000-" + digits(4), "031-000-" + digits(4), "051-0000-" + digits(4), "(02) 000-" + digits(4), "070-0000-" + digits(4)})
		return item{Kind: kind, Value: v, key: pick([]string{"shopTel", "전화번호", "대표번호", "fax"}), line: "{k}: {v}"}
	case "email":
		v := pick([]string{"user", "test.user", "kim.fake", "customer+1", "hong"}) + fmt.Sprint(n) + "@" + pick([]string{"example.com", "example.org", "test.invalid", "mall.example.co.kr"})
		return item{Kind: kind, Value: v, key: pick([]string{"email", "이메일", "contact", "mail"}), line: "{k}: {v}"}
	case "card":
		prefix, size := pick([]string{"400000", "510000", "340000", "601100", "222100"}), 16
		if strings.HasPrefix(prefix, "34") {
			size = 15
		}
		v := luhnComplete(prefix, size)
		if rng.IntN(2) == 0 && size == 16 {
			v = v[0:4] + " " + v[4:8] + " " + v[8:12] + " " + v[12:]
		}
		return item{Kind: kind, Value: v, key: pick([]string{"card", "cardNo", "카드번호", "pan"}), line: "{k}: {v}"}
	case "health_ins":
		v := fmt.Sprintf("%011d", 1+n*7919%99999999)
		key := pick([]string{"건강보험증번호", "건강보험증 번호", "보험증번호", "health_insurance_no", "insuranceNo", "피보험자 증번호"})
		return item{Kind: kind, Value: v, key: key, line: "{k}: {v}"}
	case "name_birth":
		name := pick([]string{"홍길동", "김철수", "이영희", "박영수", "김가나", "이다라", "박마바", "최사아", "정자차", "강카타", "조파하", "윤거너", "장더러", "임머버"})
		date := pick([]string{"1990-01-01", "1985.03.04", "1975년 12월 25일", "19800101", "800101", "1962/07/15", "1999-12-31"})
		sep := pick([]string{" ", ", ", " (", " / ", " 생년월일 "})
		v := name + sep + date
		if sep == " (" {
			v += ")"
		}
		return item{Kind: kind, Value: name, key: pick([]string{"customer", "고객", "대상자", "memo"}), line: "{k}: " + v}
	case "aws_access_key":
		return item{Kind: kind, Value: "AKIA" + "FAKEFAKEFAKE" + fmt.Sprintf("%04d", n), key: pick([]string{"aws_key", "accessKeyId", "key"}), line: "{k}: {v}"}
	case "slack_token":
		return item{Kind: kind, Value: "xoxb-" + "000000000000-FAKEFAKE" + fmt.Sprintf("%06d", n), key: pick([]string{"slack", "bot", "tokenValue"}), line: "{k}: {v}"}
	case "github_token":
		return item{Kind: kind, Value: "ghp_" + strings.Repeat("FAKE", 9) + "", key: pick([]string{"gh", "git_auth", "pat"}), line: "{k}: {v}"}
	case "jwt":
		return item{Kind: kind, Value: "eyJ" + "hbGciOiJub25lIn0.eyJ" + "zdWIiOiJmYWtlLXVzZXIifQ.FAKESIGNATURE" + fmt.Sprint(n), key: pick([]string{"Authorization: Bearer", "jwt", "session"}), line: "{k} {v}"}
	case "private_key":
		return item{Kind: kind, Value: "FAKEKEYBODY" + fmt.Sprint(n), key: "pem", line: "-----BEGIN RSA " + "PRIVATE KEY-----\nFAKEKEYBODY" + fmt.Sprint(n) + "\n-----END RSA " + "PRIVATE KEY-----"}
	case "assigned_secret":
		return item{Kind: kind, Value: "fakeSecret" + fmt.Sprint(1000+n) + "Zq", key: pick([]string{"db_password", "client_secret", "apiKey", "authToken"}), line: "{k} = \"{v}\""}
	case "anthropic_key":
		return item{Kind: kind, Value: "sk-ant-" + "api03-fakefakefakefakefake" + fmt.Sprint(n), key: pick([]string{"llm", "claude", "provider"}), line: "{k}: {v}"}
	case "slack_webhook":
		return item{Kind: kind, Value: "https://hooks.slack.com/services/" + "T0000FAKE/B0000FAKE/FAKEFAKEFAKEFAKE" + fmt.Sprint(n), key: pick([]string{"webhook", "notify", "alert_url"}), line: "{k}: {v}"}
	}
	panic(kind)
}

// text renders an item as one line "key: value" (or its own template).
func (it item) text() string {
	return strings.NewReplacer("{k}", it.key, "{v}", it.Value).Replace(it.line)
}

// valueOnly is what structured formats put after the key.
func (it item) valueOnly() string {
	switch it.Kind {
	case "name_birth":
		return strings.TrimPrefix(it.text(), it.key+": ")
	case "private_key":
		return it.text()
	}
	return it.Value
}

// ---- look-alikes that must stay untouched ----

var uuidish = []string{"123e4567-e89b-12d3-a456-426614174000", "550e8400-e29b-41d4-a716-446655440000", "00000000-0000-0000-0000-000000000000"}

var fixedNegatives = []string{
	`const phoneRe = /^01[016789]-?\d{3,4}-?\d{4}$/`,
	`const rrnRe = /^\d{6}-?[1-4]\d{6}$/`,
	`const emailRe = /^[^\s@]+@[^\s@]+\.[^\s@]+$/`,
	`pattern = r"^\d{2,3}-\d{3,4}-\d{4}$"`,
	`placeholder="000000-0000000"`,
	`import icon from "./assets/icon@2x.png"`,
	`background: url(../img/bg@3x.webp)`,
	`git clone git@github.com:org/repo.git`,
	`url = ssh://git@bitbucket.org/org/repo.git`,
	`"@babel/core": "^7.20.0"`,
	`npm i lodash@4.17.21 -g`,
	`yarn add typescript@latest`,
	`@Autowired private CustomerRepository repository;`,
	`// 2025-03-11 이용 약관 시행`,
	`서비스 2024-01-01 시작`,
	`접수일: '20190115',`,
	`접수일: 20190115`,
	`주문일 = "19900101"`,
	`홍길동님은 2024-05-01 에 방문`,
	`홍길동 2024-05-01 방문 예약`,
	`1990-01-01 이영수`,
	`const createdAt = 1610123456789`,
	`"updatedAt": 1701234567890`,
	`const ts = 1700000000`,
	`id=20240115123045`,
	`traceId=2024011512304512`,
	`const MAX_ROWS = 1000000`,
	`const MASK = 0100000`,
	`const SERIAL = 99999999999`,
	`const BIG = 12345678901234`,
	`"createdAt": "2024-01-15T09:30:00.123Z"`,
	`date: 2024-01-15`,
	`User-Agent: Chrome/120.0.6099.109`,
	`build 10.0.19045.3693`,
	`host 192.168.0.1 gateway 10.0.0.255`,
	`mac 00:1a:2b:3c:4d:5e`,
	`lat 37.5665 lng 126.9780`,
	`const pi = 3.141592653589793`,
	`const ratio = 0.1234567890123456`,
	`card 4111111111111112`,
	`card 7777777777777777`,
	`card 9000000000000000`,
	`건강보험 청구 12건`,
	`건강보험증번호: ''`,
	`건강보험 1234567`,
	`건강보험증 번호를 입력하세요`,
	`color: #0102030405`,
	`blob: QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo=`,
	`label: "주민등록번호를 입력하세요"`,
	`label: "휴대폰 번호 (예: 010-xxxx-xxxx)"`,
	`label: "생년월일 (예: 1990-01-01)"`,
	`label: "이메일 주소"`,
	`version: 1.2.3-beta.4`,
	`ISBN 978-89-123-4567-8`,
	`(광고) 테스트상점 무료거부 080-123-4567`,
	`order no. 2024-02-123-4567`,
	`size 1024x768 dpi 300`,
	`price 1,234,567원`,
}

func negatives(n int) string {
	switch n % 6 {
	case 0:
		return "id: " + uuidish[n%len(uuidish)]
	case 1:
		return fmt.Sprintf("sha: %x%x%x%x", rng.Uint64(), rng.Uint64(), rng.Uint32(), rng.Uint64())
	case 2:
		return fmt.Sprintf("ts: %d", 1_000_000_000_000+rng.Int64N(999_000_000_000)) // epoch ms, never with an RRN keyword
	case 3: // 16 digits with a card prefix that fail the Luhn check
		for {
			if d := fmt.Sprintf("4%015d", rng.Int64N(1e15)); !luhnOK(d) {
				return "serial: " + d
			}
		}
	}
	return fixedNegatives[(n*5+rng.IntN(3))%len(fixedNegatives)]
}

var noiseLines = []string{
	"id: 123e4567-e89b-12d3-a456-426614174000",
	"version: 1.2.3-beta.4",
	"createdAt: 2024-01-15T09:30:00.123Z",
	"const MAX_ROWS = 1000000",
	"ts: 1700000000000",
	"sha: 9c1185a5c5e9fc54612808977ee8f548b2258d31",
	"host: 192.168.0.1",
	"import icon from './icon@2x.png'",
}

// ---- file formats ----

type format struct {
	ext         string
	render      func(items []item, noise string) string
	renderPlain func(lines []string) string
}

var formats = []format{
	{"ts", func(it []item, n string) string {
		return "export const fixture = {\n" + joinLines(it, "  ", ",", func(i item) string { return i.key + ": '" + i.valueOnly() + "'" }) + "  // " + n + "\n};\n"
	}, func(l []string) string {
		return "// fixtures\n" + strings.Join(prefix(l, "// "), "\n") + "\nexport {};\n"
	}},
	{"py", func(it []item, n string) string {
		return "FIXTURE = {\n" + joinLines(it, "    ", ",", func(i item) string { return `"` + i.key + `": "` + i.valueOnly() + `"` }) + "}  # " + n + "\n"
	}, func(l []string) string { return "# fixtures\n" + strings.Join(prefix(l, "# "), "\n") + "\n" }},
	{"go", func(it []item, n string) string {
		return "package fixture\n\nvar Fixture = map[string]string{\n" + joinLines(it, "\t", ",", func(i item) string { return `"` + i.key + `": "` + i.valueOnly() + `"` }) + "}\n\n// " + n + "\n"
	}, func(l []string) string { return "package fixture\n\n" + strings.Join(prefix(l, "// "), "\n") + "\n" }},
	{"json", func(it []item, n string) string {
		return "{\n" + joinLines(it, "  ", ",", func(i item) string { return `"` + i.key + `": "` + i.valueOnly() + `"` }) + `  "note": "` + n + `"` + "\n}\n"
	}, func(l []string) string {
		b, _ := json.MarshalIndent(map[string][]string{"lines": l}, "", "  ")
		return string(b) + "\n"
	}},
	{"yaml", func(it []item, n string) string {
		return "fixture:\n" + joinLines(it, "  ", "", func(i item) string { return i.key + ": \"" + i.valueOnly() + "\"" }) + "# " + n + "\n"
	}, func(l []string) string { return "# fixtures\n" + strings.Join(prefix(l, "# "), "\n") + "\n" }},
	{"sql", func(it []item, n string) string {
		var b strings.Builder
		for _, i := range it {
			fmt.Fprintf(&b, "-- %s\nINSERT INTO sample (id, note) VALUES (1, '%s');\n", n, strings.ReplaceAll(i.text(), "'", "''"))
		}
		return b.String()
	}, func(l []string) string { return strings.Join(prefix(l, "-- "), "\n") + "\nSELECT 1;\n" }},
	{"md", func(it []item, n string) string {
		return "# 메모\n\n" + joinLines(it, "- ", "", func(i item) string { return i.text() }) + "\n> " + n + "\n\n"
	}, func(l []string) string { return "# 메모\n\n" + strings.Join(prefix(l, "- "), "\n") + "\n" }},
	{"slack.txt", func(it []item, n string) string {
		var b strings.Builder
		for k, i := range it {
			fmt.Fprintf(&b, "[2025-03-%02d 10:%02d] ops: %s 확인 부탁드려요\n", 1+k, 10+k, strings.ReplaceAll(i.text(), "\n", " "))
		}
		return b.String() + "[2025-03-09 11:00] qa: " + n + "\n"
	}, func(l []string) string { return strings.Join(prefix(l, "[2025-03-09 11:00] qa: "), "\n") + "\n" }},
	{"csv", func(it []item, n string) string {
		var b strings.Builder
		b.WriteString("id,note,memo\n")
		for k, i := range it {
			fmt.Fprintf(&b, "%d,%s,%s\n", k+1, strings.NewReplacer(",", " ", "\n", " ").Replace(i.text()), n)
		}
		return b.String()
	}, func(l []string) string { return "id,note\n" + strings.Join(prefix(l, "1,"), "\n") + "\n" }},
	{"log", func(it []item, n string) string {
		var b strings.Builder
		for _, i := range it {
			fmt.Fprintf(&b, "2025-03-11 10:21:00 INFO request %s | %s\n", strings.ReplaceAll(i.text(), "\n", " "), n)
		}
		return b.String()
	}, func(l []string) string { return strings.Join(prefix(l, "2025-03-11 10:21:00 INFO "), "\n") + "\n" }},
	{"java", func(it []item, n string) string {
		var b strings.Builder
		b.WriteString("class Fixture {\n")
		for _, i := range it {
			fmt.Fprintf(&b, "  static final String %s = \"%s\"; // %s\n", ident(i.key), strings.ReplaceAll(i.valueOnly(), "\n", "\\n"), n)
		}
		return b.String() + "}\n"
	}, func(l []string) string { return "class Fixture {\n" + strings.Join(prefix(l, "  // "), "\n") + "\n}\n" }},
	{"xml", func(it []item, n string) string {
		var b strings.Builder
		b.WriteString("<fixture>\n")
		for _, i := range it {
			fmt.Fprintf(&b, "  <item>%s</item>\n", strings.ReplaceAll(i.text(), "\n", " "))
		}
		return b.String() + "  <!-- " + n + " -->\n</fixture>\n"
	}, func(l []string) string {
		return "<fixture>\n" + strings.Join(prefix(l, "  <!-- "), " -->\n") + " -->\n</fixture>\n"
	}},
}

// ident turns a key into a Java field name.
func ident(k string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' {
			return '_'
		}
		return r
	}, k)
}

func joinLines(items []item, indent, comma string, f func(item) string) string {
	var b strings.Builder
	for _, i := range items {
		b.WriteString(indent + strings.ReplaceAll(f(i), "\n", "\\n") + comma + "\n")
	}
	return b.String()
}

func prefix(lines []string, p string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = p + l
	}
	return out
}
