package evidence

import "testing"

// TestEnumMark: a sentence's own list marker is no number of the evidence.
func TestEnumMark(t *testing.T) {
	v := Verify("서버는 다음 경우에도 거부합니다(2): '잔액이 부족합니다.'", "throw new E({ reason: '잔액이 부족합니다.' })")
	if !v.OK {
		t.Errorf("list marker counted: %+v", v.Missing)
	}
	if v := Verify("수수료는 2원입니다", "fee = 3"); v.OK {
		t.Errorf("a real number passed: %+v", v)
	}
}
