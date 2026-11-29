package groups

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"trackferry/internal/store"
	"trackferry/internal/stream"
	"trackferry/internal/takeover"
)

type startCall struct {
	dev, hardware string
	ended         bool
	trace         bool
}

type fakeStarter struct {
	mu       sync.Mutex
	starts   []startCall
	released []string
	heard    []string
	quieted  []string
}

func (f *fakeStarter) Start(_ context.Context, req takeover.Request) (store.TakeoverRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, startCall{req.DeviceID, req.Hardware, req.Ended != nil, req.Trace != nil})
	return store.TakeoverRun{DeviceID: req.DeviceID}, nil
}

func (f *fakeStarter) Release(dev string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, dev)
}

func (f *fakeStarter) Hear(dev string, _ takeover.Heard) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heard = append(f.heard, dev)
}

func (f *fakeStarter) Quiet(dev string) func(bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quieted = append(f.quieted, dev)
	return func(bool) {}
}

func (f *fakeStarter) Playing(string) bool { return false }

func (f *fakeStarter) Say(context.Context, string, func() string) error { return nil }

// volumeStarter records the group's volume alignment without touching a speaker.
type volumeStarter struct {
	fakeStarter
	mu      sync.Mutex
	volumes map[string]int
	sets    []struct {
		dev    string
		volume int
	}
}

func (f *volumeStarter) Volume(dev string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.volumes[dev]
}

func (f *volumeStarter) SetVolume(_ context.Context, dev string, volume int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes[dev] = volume
	f.sets = append(f.sets, struct {
		dev    string
		volume int
	}{dev, volume})
	return nil
}

type fixedGroup struct{}

func (fixedGroup) GroupOf(_ context.Context, _ string) (store.Group, bool) {
	return store.Group{ID: "g1", Members: []string{"d1", "d2", "d3"}}, true
}

func TestReportSkewLogsAlignment(t *testing.T) {
	old := groupSkewAfter
	groupSkewAfter = 10 * time.Millisecond
	defer func() { groupSkewAfter = old }()
	var buf bytes.Buffer
	e := &Engine{
		Log:  slog.New(slog.NewTextHandler(&buf, nil)),
		Name: func(string) string { return "客厅" },
	}
	at := time.Now()
	req := takeover.Request{DeviceID: "d1", Track: takeover.Track{Fetches: func() []stream.Fetch {
		return []stream.Fetch{
			{At: at, Remote: "192.168.1.10"},
			{At: at.Add(120 * time.Millisecond), Remote: "192.168.1.11"},
		}
	}}}
	e.reportSkew(context.Background(), req, []string{"d2"})
	if !strings.Contains(buf.String(), "最大偏差ms=120") {
		t.Fatalf("skew not reported: %s", buf.String())
	}
}

func TestEngineAlignsGroupVolumeAtStart(t *testing.T) {
	inner := &volumeStarter{volumes: map[string]int{"d1": 34, "d2": 9, "d3": 9}}
	e := &Engine{Inner: inner, Groups: fixedGroup{}}
	if _, err := e.Start(context.Background(), takeover.Request{DeviceID: "d2"}); err != nil {
		t.Fatal(err)
	}
	inner.mu.Lock()
	defer inner.mu.Unlock()
	if len(inner.sets) != 2 {
		t.Fatalf("volume sets = %+v, want one for each non-leader member", inner.sets)
	}
	want := map[string]int{"d2": 34, "d3": 34}
	for _, set := range inner.sets {
		if got := want[set.dev]; got != set.volume {
			t.Fatalf("set %s = %d, want %d", set.dev, set.volume, got)
		}
	}
	if inner.volumes["d1"] != 34 || inner.volumes["d2"] != 34 || inner.volumes["d3"] != 34 {
		t.Fatalf("volumes after start = %+v, want all 34", inner.volumes)
	}
}

func TestEngineFansOutToOneQueue(t *testing.T) {
	inner := &fakeStarter{}
	e := &Engine{
		Inner:    inner,
		Groups:   fixedGroup{},
		Hardware: func(id string) string { return "HW-" + id },
	}
	_, err := e.Start(context.Background(), takeover.Request{
		DeviceID: "d1", Hardware: "LX06", Ended: func(takeover.End) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(inner.starts) != 3 {
		t.Fatalf("starts = %+v, want one per member", inner.starts)
	}
	if inner.starts[0].dev != "d1" || !inner.starts[0].ended {
		t.Fatalf("primary run = %+v", inner.starts[0])
	}
	for _, c := range inner.starts[1:] {
		if c.ended {
			t.Fatalf("peer run must not advance the queue: %+v", c)
		}
		if c.hardware != "HW-"+c.dev {
			t.Fatalf("peer hardware = %q, want HW-%s", c.hardware, c.dev)
		}
	}

	e.Release("d1")
	e.Hear("d1", takeover.Heard{Control: "next"})
	if len(inner.released) != 3 || len(inner.heard) != 3 {
		t.Fatalf("release=%v hear=%v, want all three members", inner.released, inner.heard)
	}
}
