package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestDeviceGroups(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "groups.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	found := []DiscoveredDevice{
		{DeviceID: "d1", Name: "左", Model: "LX06", Hardware: "LX06", Presence: "online"},
		{DeviceID: "d2", Name: "右", Model: "LX06", Hardware: "LX06", Presence: "online"},
		{DeviceID: "d3", Name: "厨房", Model: "LX06", Hardware: "LX06", Presence: "online"},
	}
	if _, err := s.SyncDevices(ctx, found, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"d1", "d2", "d3"} {
		if _, err := s.SetDeviceMode(ctx, id, ModeTakeover); err != nil {
			t.Fatal(err)
		}
	}
	g, err := s.CreateGroup(ctx, "立体声", []string{"d1", "d2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Members) != 2 || g.ID == "" {
		t.Fatalf("new group = %+v", g)
	}
	if got, ok := s.GroupOf(ctx, "d2"); !ok || got.ID != g.ID {
		t.Fatalf("GroupOf(d2) = %+v, %v", got, ok)
	}
	all, err := s.Groups(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("Groups = %+v, %v", all, err)
	}

	// A device may be in only one group. Moving d2 leaves the first group with one
	// member, so that group disappears.
	if _, err := s.CreateGroup(ctx, "客厅", []string{"d2", "d3"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.GroupOf(ctx, "d2"); !ok || got.Name != "客厅" {
		t.Fatalf("d2 should now be in 客厅, got %+v, %v", got, ok)
	}
	if _, ok := s.GroupOf(ctx, "d1"); ok {
		t.Fatal("d1 should no longer be in a group")
	}
	all, _ = s.Groups(ctx)
	if len(all) != 1 {
		t.Fatalf("want one group left, got %+v", all)
	}

	if err := s.DeleteGroup(ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.GroupOf(ctx, "d3"); ok {
		t.Fatal("group was not deleted")
	}
}

func TestGroupRejectsObserveSpeaker(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "groups.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, _ = s.SyncDevices(ctx, []DiscoveredDevice{
		{DeviceID: "a", Name: "A", Hardware: "LX06", Presence: "online"},
		{DeviceID: "b", Name: "B", Hardware: "LX06", Presence: "online"},
	}, time.Now())
	if _, err := s.CreateGroup(ctx, "不该建", []string{"a", "b"}); err == nil {
		t.Fatal("observe speakers must not be allowed into a takeover group")
	}
}
