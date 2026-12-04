package providers

import (
	"testing"
	"time"
)

func TestOpenCodeKeyFile(t *testing.T) {
	conf := `{
  // a comment
  "provider": {"openrouter": {"options": {"apiKey": "{file:~/secrets/or.key}"}}},
  "share": "disabled"
}`
	if got := OpenCodeKeyFile(conf); got != "~/secrets/or.key" {
		t.Fatalf("%q", got)
	}
	if OpenCodeKeyFile(`{"provider": {"openrouter": {"options": {"apiKey": "sk-or-inline"}}}}`) != "" {
		t.Fatal("an inline key is not a file")
	}
}

func TestOpenRouterQuotas(t *testing.T) {
	body := []byte(`{"data": {"limit": 0, "limit_remaining": 0, "free_model_daily_requests": {"used": 250, "limit": 1000, "remaining": 750}}}`)
	q, err := OpenRouterQuotas(body, time.Date(2026, 11, 28, 23, 0, 0, 0, time.UTC))
	if err != nil || len(q.Windows) != 1 {
		t.Fatal(q, err)
	}
	w := q.Windows[0]
	if w.Window != "jour" || w.Utilization != 25 || w.ResetAt != "2026-11-29T00:00:00Z" {
		t.Fatalf("%+v", w)
	}
	if _, err := OpenRouterQuotas([]byte(`{"data": {}}`), time.Now()); err == nil {
		t.Fatal("no allowance read")
	}
}
