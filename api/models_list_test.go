package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCodexCatalog(t *testing.T) {
	out := `WARNING: something
{"models":[{"slug":"gpt-a","display_name":"GPT A","visibility":"list","supported_in_api":true},
{"slug":"gpt-hidden","display_name":"Hidden","visibility":"hide","supported_in_api":true},
{"slug":"gpt-chat-only","display_name":"Chat only","visibility":"list","supported_in_api":false}]}`
	all, err := parseCodexCatalog(out, false)
	if err != nil || len(all) != 2 || all[0].ID != "gpt-a" || all[1].ID != "gpt-chat-only" {
		t.Fatalf("sign-in list = %+v %v", all, err)
	}
	api, _ := parseCodexCatalog(out, true)
	if len(api) != 1 || api[0].ID != "gpt-a" {
		t.Fatalf("API-key list = %+v", api)
	}
	if _, err := parseCodexCatalog("no json", false); err == nil {
		t.Fatal("no error without a catalog")
	}
}

func TestParseCopilotModels(t *testing.T) {
	help := "  `logLevel`: x\n\n  `model`: AI model to use. Refer to `copilot help providers`.\n    - \"claude-sonnet-5.5\"\n    - \"gpt-6.2\"\n    - \"bad name; rm -rf\"\n\n  `next`: y\n    - \"not-a-model\"\n"
	got, err := parseCopilotModels(help)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "auto,claude-sonnet-5.5,gpt-6.2" {
		t.Fatalf("copilot models = %v", ids)
	}
}

func TestCompatibleModelList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer local-key-123456" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"llama3.3:70b"},{"id":"qwen3:32b"},{"id":"bad id with spaces"}]}`))
	}))
	defer srv.Close()
	a, _ := newModelAPI(t, testModelKey)
	h := a.Handler()
	rec := modelReq(t, h, "POST", "/api/models", `{"kind":"openai-compatible","base_url":"`+srv.URL+`/v1","model":"llama3.3:70b","secret":"local-key-123456"}`)
	var p modelProfileView
	if err := jsonUnmarshal(rec.Body.Bytes(), &p); err != nil || p.ID == "" {
		t.Fatalf("create: %s", rec.Body)
	}
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/models", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"qwen3:32b"`) || strings.Contains(rec.Body.String(), "bad id") {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	list := modelReq(t, h, "GET", "/api/models", "")
	if !strings.Contains(list.Body.String(), `"available_at"`) {
		t.Fatal("list not kept on the profile")
	}
}
