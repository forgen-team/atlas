package eval

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Draft calls ask for the workspace's output language; an English question
// whose quote is copied from Korean material is grounded like a Korean one.
func TestDraftOutputLanguage(t *testing.T) {
	db := draftDB(t)
	seedSources(t, db)
	if err := outlang.Save(ctx, db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var systems []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			System   []struct{ Text string }    `json:"system"`
			Messages []struct{ Content string } `json:"messages"`
		}
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		systems = append(systems, body.System[0].Text)
		mu.Unlock()
		text := "no JSON"
		if strings.Contains(body.Messages[0].Content, "위치: PAY-7") {
			text = questionsJSON(map[string]any{"type": "policy", "question": "Up to how many days after payment is a refund automatic?",
				"expected": "Only within 7 days of payment; after that an operator approves it.", "quotes": []string{"결제 후 7일 이내에만 자동 환불하고"}, "answerable": true})
		}
		out, _ := json.Marshal(map[string]any{"model": "m", "content": []map[string]string{{"type": "text", "text": text}},
			"usage": map[string]int{"input_tokens": 10, "output_tokens": 10}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	res, err := Draft(ctx, db, draftClient(t, db, srv.URL, llm.ProviderAnthropic, true), ws, DraftOptions{From: []string{"issue"}, Max: 1})
	if err != nil || res.Created != 1 {
		t.Fatalf("draft = %+v %v", res, err)
	}
	for _, s := range systems {
		if !strings.Contains(s, "Write the output in English.") || strings.Contains(s, "_example}") || strings.Contains(s, "○○") {
			t.Fatalf("en draft system:\n%s", s)
		}
	}
	if ko := draftSystemFor(outlang.KO); !strings.Contains(ko, "Korean (한국어)") || !strings.Contains(ko, "○○ 조건이면") {
		t.Fatalf("ko draft system:\n%s", ko)
	}
}
