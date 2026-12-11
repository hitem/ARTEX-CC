package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/traffic"
)

func TestHandleTrafficDetail_Metadata(t *testing.T) {
	tr, err := traffic.Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	db := tr.DB()
	if _, err := db.Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path,identity,tag_valid,client_addr)
VALUES('1700001200-0001',1700001200,'api.example.com','GET','/login','http://api.example.com/login',200,'text/html',0,2,'','chat/1',1,'127.0.0.1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO exchange_bodies(id,req_head,resp_head,resp_body) VALUES('1700001200-0001','GET /login HTTP/1.1','HTTP/1.1 200 OK',?)`, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	h := New(&mockStore{}, tr, 1, 10).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/traffic/1700001200-0001", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		ID         string `json:"id"`
		TS         int64  `json:"ts"`
		Host       string `json:"host"`
		Method     string `json:"method"`
		URL        string `json:"url"`
		Status     int    `json:"status"`
		Identity   string `json:"identity"`
		ClientAddr string `json:"client_addr"`
		Request    string `json:"request"`
		Response   string `json:"response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	if got.ID != "1700001200-0001" || got.TS != 1700001200 || got.Host != "api.example.com" || got.Method != "GET" ||
		got.URL != "http://api.example.com/login" || got.Status != 200 || got.Identity != "chat/1" || got.ClientAddr != "127.0.0.1" {
		t.Fatalf("metadata = %+v, body %s", got, rec.Body)
	}
	if got.Request == "" || got.Response == "" {
		t.Fatalf("bodies missing: %s", rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/traffic/does-not-exist", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown exchange = %d %s, want 404", rec.Code, rec.Body)
	}
}
