package policy

import "testing"

func TestStoreKeyUnwritten(t *testing.T) {
	src := `export class MailerService {
  async log(to, code) {
    await this.redis.set(` + "`captcha:${to}`" + `, code, 'EX', 300)
    await this.redis.set(` + "`captcha:${to}:limit`" + `, 1, 'EX', 60)
  }
  async checkLimit(to) {
    const limit = await this.redis.get(` + "`captcha:${to}:limit`" + `)
    if (limit)
      throw new BusinessException(ErrorEnum.TOO_MANY_REQUESTS)
    const countOfDay = await this.redis.get(` + "`captcha:${to}:limit-day`" + `)
    if (countOfDay > LIMIT_TIME)
      throw new BusinessException(ErrorEnum.MAXIMUM_FIVE_VERIFICATION_CODES_PER_DAY)
  }
}
`
	fs := scanSrc(t, "src/mailer.service.ts", src)
	written := map[string]bool{}
	for _, k := range fs.keys {
		written["s|"+k] = true
	}
	for _, k := range []string{"captcha:*", "captcha:*:limit"} {
		if !written["s|"+k] {
			t.Errorf("write of %q not seen in %v", k, fs.keys)
		}
	}
	if written["s|captcha:*:limit-day"] {
		t.Errorf("a read counted as a write: %v", fs.keys)
	}
	sigs := fs.signals
	for i := range sigs {
		sigs[i].Source = "s"
	}
	markUnwritten(sigs, written)
	got := map[string]Signal{}
	for _, s := range sigs {
		got[s.Text] = s
	}
	if s := got["countOfDay > LIMIT_TIME"]; s.StoreKey != "captcha:*:limit-day" || !s.Unwritten {
		t.Errorf("daily limit: key %q unwritten %v, want captcha:*:limit-day true", s.StoreKey, s.Unwritten)
	}
	if s := got["limit"]; s.StoreKey != "captcha:*:limit" || s.Unwritten {
		t.Errorf("minute limit: key %q unwritten %v, want captcha:*:limit false", s.StoreKey, s.Unwritten)
	}
}

func TestStoreKeyShape(t *testing.T) {
	src := "const a = `user:${id}:x`\nconst b = 'https://x.io/a'\nconst c = 'hello world: hi'\nconst d = `${a}:${b}`\nconst e = 'plain'\n"
	fs := scanSrc(t, "src/k.ts", src)
	if len(fs.keys) != 1 || fs.keys[0] != "user:*:x" {
		t.Fatalf("keys = %v, want [user:*:x]", fs.keys)
	}
}
