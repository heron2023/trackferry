package takeover

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"trackferry/internal/store"
	"trackferry/internal/stream"
)

type fixedGroupResolver struct {
	group store.Group
	ok    bool
}

func (f fixedGroupResolver) GroupOf(context.Context, string) (store.Group, bool) {
	return f.group, f.ok
}

func TestDispatcherGatesGroupStream(t *testing.T) {
	s := stream.New("http://nas", t.TempDir())
	h, err := s.Tone()
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{
		Streams: s,
		Groups:  fixedGroupResolver{store.Group{ID: "g", Members: []string{"d1", "d2", "d3"}}, true},
		Mode: func(id string) string {
			if id == "d3" {
				return store.ModeObserve
			}
			return store.ModeTakeover
		},
	}
	d.gate(h, "d1")
	if !h.Gated() {
		t.Fatal("a group stream was not gated")
	}
	path := strings.TrimPrefix(h.URL, "http://nas")
	first := httptest.NewRequest(http.MethodGet, path, nil)
	first.RemoteAddr = "192.168.1.10:1111"
	second := httptest.NewRequest(http.MethodGet, path, nil)
	second.RemoteAddr = "192.168.1.11:2222"
	done1, done2 := make(chan struct{}), make(chan struct{})
	go func() { s.ServeHTTP(httptest.NewRecorder(), first); close(done1) }()
	select {
	case <-done1:
		t.Fatal("first speaker served before the second arrived")
	case <-time.After(50 * time.Millisecond):
	}
	go func() { s.ServeHTTP(httptest.NewRecorder(), second); close(done2) }()
	for _, ch := range []<-chan struct{}{done1, done2} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("the two active members were not released together")
		}
	}
	// d3 was observing, so only d1 and d2 were expected: a third request is not held.
	third := httptest.NewRequest(http.MethodGet, path, nil)
	third.RemoteAddr = "192.168.1.12:3333"
	done3 := make(chan struct{})
	go func() { s.ServeHTTP(httptest.NewRecorder(), third); close(done3) }()
	select {
	case <-done3:
	case <-time.After(time.Second):
		t.Fatal("an excluded member was held by the barrier")
	}
}

func TestDispatcherDoesNotGateSoloSpeaker(t *testing.T) {
	s := stream.New("http://nas", t.TempDir())
	h, err := s.Tone()
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{Streams: s, Groups: fixedGroupResolver{store.Group{Members: []string{"d1"}}, true}}
	d.gate(h, "d1")
	if h.Gated() {
		t.Fatal("a one-speaker stream must not be held")
	}
	d = &Dispatcher{Streams: s}
	d.gate(h, "d1")
	if h.Gated() {
		t.Fatal("a stream without a group must not be held")
	}
}
