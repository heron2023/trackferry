package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"trackferry/internal/store"
)

func TestGroupsAPI(t *testing.T) {
	s, tok := newServer(t)
	ctx := context.Background()
	if _, err := s.Store.SyncDevices(ctx, []store.DiscoveredDevice{
		{DeviceID: "d1", Name: "书房", Hardware: "LX06"},
		{DeviceID: "d2", Name: "厨房", Hardware: "LX06"},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"d1", "d2"} {
		if _, err := s.Store.SetDeviceMode(ctx, id, store.ModeTakeover); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := call(http.MethodPost, "/api/groups", `{"name":"同步","members":["d1","d2"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created["id"] == nil {
		t.Fatalf("create body = %s, %v", rec.Body.String(), err)
	}
	listed, body := do(t, h, "/api/groups", tok)
	if listed.Code != http.StatusOK || len(body["groups"].([]any)) != 1 {
		t.Fatalf("list = %d %v", listed.Code, body)
	}
	del := call(http.MethodDelete, "/api/groups/"+created["id"].(string), "")
	if del.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", del.Code, del.Body.String())
	}
}
