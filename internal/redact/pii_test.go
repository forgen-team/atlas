package redact

import (
	"errors"
	"strings"
	"testing"
)

// All values are made up: sequential tails, 0000 middles, example domains.
func TestTextMasksPII(t *testing.T) {
	cases := []struct{ in, kind string }{
		{"주민번호 800101-1234567 입니다", "rrn"},
		{`{"rrn":"8001011234567"}`, "rrn"},
		{"ssn=1210153234567", "rrn"}, // leading 1 plain: keyword on the line
		{"외국인 900101-5234567", "frn"},
		{"연락처 010-1234-5678", "mobile"},
		{"tel:01012345678", "mobile"},
		{"+82 10-1234-5678", "mobile"},
		{"010.1234.5678", "mobile"},
		{"011-123-4567", "mobile"},
		{"문의 02-123-4567", "phone"},
		{"문의 (031) 1234-5678", "phone"},
		{"mail to hong.gildong+x@shop.example.com", "email"},
		{"user@example.com", "email"},
		{"card 4111 1111 1111 1111", "card"},
		{"card=4111111111111111", "card"},
		{"amex 3782 822463 10005", "card"},
		{"건강보험증 번호: 12345678901", "health_ins"},
		{"health_insurance_no = '1-2345-6789-01'", "health_ins"},
		{"홍길동 1990-01-01", "name_birth"},
		{"고객 김철수 (900101)", "name_birth"},
		{"박영희, 생년월일 1985년 3월 4일", "name_birth"},
		{"생년월일 1990.01.01 이영수", "name_birth"},
		{`{name: "홍길동", birth: "1990-01-01"}`, "name_birth"},
	}
	for _, c := range cases {
		out, n, kinds := Text(c.in)
		if n != 1 || len(kinds) != 1 || kinds[0] != c.kind || !strings.Contains(out, MaskPII(c.kind)) {
			t.Errorf("Text(%q) = %q n=%d kinds=%v, want one %s", c.in, out, n, kinds, c.kind)
		}
	}
}

func TestTextLeavesNonPIIAlone(t *testing.T) {
	for _, in := range []string{
		"id 123e4567-e89b-12d3-a456-426614174000",
		"sha 9c1185a5c5e9fc54612808977ee8f548b2258d31",
		"const ts = 1700000000000", // epoch ms, no valid date
		"createdAt: 1701234567890", // epoch ms that looks like an RRN (leading 1, no keyword)
		"at 2024-01-15T09:30:00.123Z",
		"version 1.2.3-beta.4 build 20240115",
		"const MAX = 1000000; const SIZE = 01000000;",
		"id 2024011512304512", // 16-digit timestamp, no card prefix
		"id 4111111111111112", // fails Luhn
		"pi 3.141592653589793",
		"ip 192.168.0.1 mac 00:1a:2b:3c:4d:5e",
		"const re = /^01[016789]-?\\d{3,4}-?\\d{4}$/",
		"const re = /^\\d{6}-?[1-4]\\d{6}$/",
		"const re = /^[^\\s@]+@[^\\s@]+\\.[^\\s@]+$/",
		"import logo from './logo@2x.png'",
		"git clone git@github.com:org/repo.git",
		`"lodash@4.17.21": "resolved"`,
		"@Component({selector: 'x'}) import x from '@types/node'",
		"건강보험 청구 건수 12345",    // keyword but not 11 digits
		"serial 12345678901",  // 11 digits without keyword
		"이용 약관 2024-01-01 시행", // not a name
		"서비스 2024-01-01",      // surname-looking common word
		"홍길동님 안녕하세요",          // name without a date
		"2024-01-15 수정",
		"접수일: '20190115',",  // hangul key + colon
		"홍길동 2024-01-15",    // recent date is a document date, not a birth date
		"1990-01-01 이영수",    // reversed order needs a birth label
		"김철수: 1990-01-01",   // 'name:' reads as a key
		"무료거부 080-123-4567", // toll-free business line
		"1000-02-123-4567",
		"x 2024-02-123-4567",
	} {
		if out, n, _ := Text(in); n != 0 || out != in {
			t.Errorf("Text(%q) masked %d: %q", in, n, out)
		}
	}
}

func TestTextIdempotent(t *testing.T) {
	in := "홍길동 1990-01-01 010-1234-5678 user@example.com 800101-1234567 token=\"abcdefgh1234\""
	once, _, _ := Text(in)
	twice, n, _ := Text(once)
	if once != twice || n != 0 {
		t.Errorf("not idempotent: %q -> %q (n=%d)", once, twice, n)
	}
}

func TestLuhn(t *testing.T) {
	for d, want := range map[string]bool{"4111111111111111": true, "378282246310005": true, "4111111111111112": false} {
		if luhn(d) != want {
			t.Errorf("luhn(%s) != %v", d, want)
		}
	}
}

func TestOutbound(t *testing.T) {
	out, rep, err := Outbound("a 010-1234-5678 b "+"AKIA"+"FAKEFAKEFAKE0001"+" c «PII:email»", Denylist{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "1234-5678") || strings.Contains(out, "AKIAFAKE") {
		t.Errorf("not masked: %q", out)
	}
	if rep.Counts["mobile"] != 1 || rep.Counts["aws_access_key"] != 1 || rep.Total != 2 || rep.Markers != 3 || rep.Bytes != len(out) {
		t.Errorf("report = %+v", rep)
	}
}

func TestOutboundDenylist(t *testing.T) {
	deny := Denylist{Paths: []string{"hr/", "./apps/payroll"}, Channels: []string{"#hr-private"}, ProjectKeys: []string{"HR"}}
	denied := []string{
		"see hr/people.md",
		"file: /hr/people.md",
		"(apps/payroll/main.go:10)",
		"apps/payroll",
		"from #HR-Private yesterday",
		"ticket HR-123 says",
	}
	for _, in := range denied {
		if _, _, err := Outbound(in, deny); !errors.Is(err, ErrDenied) {
			t.Errorf("Outbound(%q) err = %v, want ErrDenied", in, err)
		}
	}
	allowed := []string{
		"src/hr/people.md", // not a prefix of the path
		"apps/payroll2/main.go",
		"#hr-private-docs", // different channel
		"#hr-privateer",
		"CHR-123 and HRX-1 and HR-x",
		"ordinary text",
	}
	for _, in := range allowed {
		if _, _, err := Outbound(in, deny); err != nil {
			t.Errorf("Outbound(%q) err = %v", in, err)
		}
	}
}

func TestOutboundSizeLimit(t *testing.T) {
	_, _, err := Outbound(strings.Repeat("a", 101), Denylist{MaxBytes: 100})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	if _, _, err := Outbound(strings.Repeat("a", 100), Denylist{MaxBytes: 100}); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if _, _, err := Outbound(strings.Repeat("a", MaxOutboundBytes+1), Denylist{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("default limit: %v", err)
	}
}
