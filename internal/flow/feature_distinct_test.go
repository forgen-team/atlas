package flow

import (
	"reflect"
	"testing"
)

// Features a shared table named alike keep the name once (the most used,
// first in list order) and the others say which one they are by their path word.
func TestDistinctNames(t *testing.T) {
	list := []Feature{
		{ID: "medical-certificate", Name: "수금상세"},
		{ID: "receipt", Name: "수금"},
		{ID: "injury-certificate", Name: "수금상세"},
		{ID: "opinion", Name: "수금상세"},
		{ID: "attachment", Name: "첨부파일"},
		{ID: "attachment~internal-erp-backend", Name: "첨부파일", repo: "internal-erp-backend"},
	}
	DistinctNames(list)
	var got []string
	for _, f := range list {
		got = append(got, f.Name)
	}
	want := []string{"수금상세", "수금", "수금상세 (Injury certificate)", "수금상세 (Opinion)", "첨부파일", "첨부파일 (Attachment)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("names %q, want %q", got, want)
	}
}
