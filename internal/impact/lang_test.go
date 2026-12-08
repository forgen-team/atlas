package impact

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// The L7 prompt asks for the workspace's output language (none stored = ko).
func TestL7OutputLanguage(t *testing.T) {
	db := fixture(t, "")
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var system string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			System []struct{ Text string } `json:"system"`
		}
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		system = body.System[0].Text
		mu.Unlock()
		_, _ = w.Write([]byte(`{"model":"m","content":[{"type":"text","text":"{\"summary\":[]}"}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	t.Cleanup(srv.Close)
	s := egress.Defaults()
	s.Provider = llm.ProviderAnthropic
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	client := &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: srv.URL, RetryDelay: time.Millisecond}}
	for _, c := range []struct {
		lang outlang.Lang
		want string
	}{{"", "Write the output in Korean (한국어)."}, {outlang.EN, "Write the output in English."}} {
		if c.lang != "" {
			if err := outlang.Save(ctx, db, c.lang); err != nil {
				t.Fatal(err)
			}
		}
		if res := Summarize(ctx, db, client, g); res.Status != SummaryOK {
			t.Fatalf("%s: %+v", c.lang, res)
		}
		mu.Lock()
		got := system
		mu.Unlock()
		if !strings.Contains(got, c.want) || strings.Contains(got, "{language}") {
			t.Errorf("%q system:\n%s", c.lang, got)
		}
	}
}
