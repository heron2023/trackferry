// Package groups adds multi-room playback to TrackFerry as a thin wrapper around the
// takeover engine. A group is a playback target: any member's voice command or web
// action starts the same run on every speaker, while one queue (the one that received
// the command) drives the group.
package groups

import (
	"context"
	"log/slog"
	"time"

	"trackferry/internal/live"
	"trackferry/internal/store"
	"trackferry/internal/takeover"
)

// Resolver finds the group a speaker belongs to. *store.Store implements it.
type Resolver interface {
	GroupOf(ctx context.Context, deviceID string) (store.Group, bool)
}

// Optional capabilities of the inner engine. They are kept out of takeover.Starter so
// single-speaker setups and existing test doubles stay unchanged.
type volumeReader interface {
	Volume(deviceID string) int
}

type volumeSetter interface {
	SetVolume(ctx context.Context, deviceID string, volume int) error
}

// Engine fans a takeover out to the other members of a speaker's group.
// Start/Release/Hear/Quiet are the paths the dispatcher uses for playback; Say stays
// on the speaker that was spoken to, so a group does not answer in several voices.
type Engine struct {
	Inner    takeover.Starter
	Groups   Resolver
	Live     *live.Hub
	Hardware func(deviceID string) string
	Name     func(deviceID string) string
	// Mode filters out members that have since been switched away from takeover.
	Mode func(deviceID string) string
	Log  *slog.Logger
}

func (e *Engine) members(ctx context.Context, dev string) ([]string, bool) {
	if e == nil || e.Groups == nil {
		return nil, false
	}
	g, ok := e.Groups.GroupOf(ctx, dev)
	if !ok || len(g.Members) < 2 {
		return nil, false
	}
	members := make([]string, 0, len(g.Members))
	for _, id := range g.Members {
		if id != dev && e.Mode != nil {
			if mode := e.Mode(id); mode != "" && mode != store.ModeTakeover {
				continue // no longer allowed to take over
			}
		}
		members = append(members, id)
	}
	if len(members) < 2 {
		return nil, false
	}
	return members, true
}

func (e *Engine) hardware(dev, fallback string) string {
	if e.Hardware != nil {
		if h := e.Hardware(dev); h != "" {
			return h
		}
	}
	return fallback
}

func (e *Engine) name(dev string) string {
	if e.Name != nil {
		return e.Name(dev)
	}
	return dev
}

// alignVolume starts every member at the main speaker's level. Takeover remembers each
// speaker's volume separately and restores it after its momentary mute; without this a
// group can restore two different levels and play visibly louder on one member.
func (e *Engine) alignVolume(ctx context.Context, leader string, members []string) {
	reader, ok := e.Inner.(volumeReader)
	if !ok {
		return
	}
	setter, ok := e.Inner.(volumeSetter)
	if !ok {
		return
	}
	volume := reader.Volume(leader)
	if volume <= 0 {
		return
	}
	for _, id := range members {
		if id == leader {
			continue
		}
		if err := setter.SetVolume(ctx, id, volume); err != nil && e.Log != nil {
			e.Log.Warn("设备组　音量没有拉齐", "组", e.name(leader), "音箱", e.name(id), "音量", volume, "原因", err)
		}
	}
}

// Start begins the run on the speaker that was asked, then on its peers. The run that
// is returned (and the queue callback that advances the list) belongs to the first one.
func (e *Engine) Start(ctx context.Context, req takeover.Request) (store.TakeoverRun, error) {
	members, ok := e.members(ctx, req.DeviceID)
	if !ok {
		return e.Inner.Start(ctx, req)
	}
	e.alignVolume(ctx, members[0], members)
	run, err := e.Inner.Start(ctx, req)
	for _, id := range members {
		if id == req.DeviceID {
			continue
		}
		peer := req
		peer.DeviceID = id
		peer.Hardware = e.hardware(id, req.Hardware)
		peer.Ended = nil // one queue drives the whole group
		peer.Trace = e.Live.Begin(live.Flow{Kind: req.Kind, DeviceID: id, Device: e.name(id), Said: req.Track.Label})
		if _, peerErr := e.Inner.Start(ctx, peer); peerErr != nil && e.Log != nil {
			e.Log.Warn("设备组　有音箱没有跟上", "组", e.name(req.DeviceID), "音箱", e.name(id), "原因", peerErr)
		}
	}
	if req.Track.Fetches != nil && e.Log != nil {
		go e.reportSkew(context.WithoutCancel(ctx), req, members)
	}
	return run, err
}

// reportSkew logs how far apart the speakers began pulling the shared stream. The
// barrier lines up delivery; a speaker's decoder and DAC are still its own clock, so
// this number is an alignment measurement, not a promise of sample accuracy.
func (e *Engine) reportSkew(ctx context.Context, req takeover.Request, peers []string) {
	select {
	case <-time.After(groupSkewAfter):
	case <-ctx.Done():
		return
	}
	first := map[string]time.Time{}
	for _, f := range req.Track.Fetches() {
		if f.Remote == "" {
			continue
		}
		if t, ok := first[f.Remote]; !ok || f.At.Before(t) {
			first[f.Remote] = f.At
		}
	}
	if len(first) < 2 {
		return
	}
	var min, max time.Time
	for _, t := range first {
		if min.IsZero() || t.Before(min) {
			min = t
		}
		if t.After(max) {
			max = t
		}
	}
	e.Log.Info("设备组　起播对齐", "组", e.name(req.DeviceID), "成员数", len(first),
		"最大偏差ms", max.Sub(min).Milliseconds(), "其他成员", len(peers))
}

// groupSkewAfter gives every member time to pass the stream barrier before measuring.
var groupSkewAfter = 3 * time.Second

// Release stops the guard on every member of the group.
func (e *Engine) Release(dev string) {
	e.Inner.Release(dev)
	members, ok := e.members(context.Background(), dev)
	if !ok {
		return
	}
	for _, id := range members {
		if id != dev {
			e.Inner.Release(id)
		}
	}
}

// Hear tells every member what was said to one of them.
func (e *Engine) Hear(dev string, h takeover.Heard) {
	e.Inner.Hear(dev, h)
	members, ok := e.members(context.Background(), dev)
	if !ok {
		return
	}
	for _, id := range members {
		if id != dev {
			e.Inner.Hear(id, h)
		}
	}
}

// Quiet hushes every member while a command is being understood. The returned function
// ends it everywhere.
func (e *Engine) Quiet(dev string) func(bool) {
	undo := []func(bool){e.Inner.Quiet(dev)}
	members, ok := e.members(context.Background(), dev)
	if !ok {
		return func(back bool) {
			for _, f := range undo {
				if f != nil {
					f(back)
				}
			}
		}
	}
	for _, id := range members {
		if id != dev {
			undo = append(undo, e.Inner.Quiet(id))
		}
	}
	return func(back bool) {
		for _, f := range undo {
			if f != nil {
				f(back)
			}
		}
	}
}

// Playing reports whether the group is sounding on the speaker or any of its peers.
func (e *Engine) Playing(dev string) bool {
	if e.Inner.Playing(dev) {
		return true
	}
	members, ok := e.members(context.Background(), dev)
	if !ok {
		return false
	}
	for _, id := range members {
		if id != dev && e.Inner.Playing(id) {
			return true
		}
	}
	return false
}

// Say answers on the speaker that was spoken to. A group should not talk in several
// voices at once.
func (e *Engine) Say(ctx context.Context, dev string, work func() string) error {
	return e.Inner.Say(ctx, dev, work)
}
