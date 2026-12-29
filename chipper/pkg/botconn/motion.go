package botconn

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

const (
	firstSDKTag = int32(vectorpb.ActionTagConstants_FIRST_SDK_TAG)
	lastSDKTag  = int32(vectorpb.ActionTagConstants_LAST_SDK_TAG)

	// RobotStateFreshness: a live Vector reports his state about 30 times a second. Allow for a Wi-Fi hiccup,
	// then stop motion if nothing new has arrived.
	RobotStateFreshness = 700 * time.Millisecond
)

var sdkTags = struct {
	sync.Mutex
	next int32
	busy map[int32]bool
}{next: firstSDKTag, busy: make(map[int32]bool)}

func reserveSDKActionTag() (int32, error) {
	sdkTags.Lock()
	defer sdkTags.Unlock()
	for range lastSDKTag - firstSDKTag + 1 {
		tag := sdkTags.next
		sdkTags.next++
		if sdkTags.next > lastSDKTag {
			sdkTags.next = firstSDKTag
		}
		if !sdkTags.busy[tag] {
			sdkTags.busy[tag] = true
			return tag, nil
		}
	}
	return 0, errors.New("no SDK action tag available")
}

// WithSDKActionTag reserves a firmware SDK tag until the action RPC returns.
func WithSDKActionTag(call func(tag int32) error) error {
	tag, err := reserveSDKActionTag()
	if err != nil {
		return err
	}
	defer func() {
		sdkTags.Lock()
		delete(sdkTags.busy, tag)
		sdkTags.Unlock()
	}()
	return call(tag)
}

// ReadFreshRobotState cancels a stalled stream receive. The stream must have
// been opened with the context cancelled by cancelReceive.
func ReadFreshRobotState(cancelReceive context.CancelFunc, recv func() (*vectorpb.RobotState, error)) (*vectorpb.RobotState, error) {
	deadline := time.AfterFunc(RobotStateFreshness, cancelReceive)
	state, err := recv()
	if !deadline.Stop() {
		return nil, context.DeadlineExceeded
	}
	return state, err
}

type motorStop func(context.Context) error

type wheelSlot struct {
	sync.Mutex
	active     *WheelCommand
	latest     *WheelCommand
	manualStop motorStop
	hazard     string
}

var wheelSlots sync.Map

func wheelFor(serial string) *wheelSlot {
	key := strings.ToLower(strings.TrimSpace(serial))
	value, _ := wheelSlots.LoadOrStore(key, &wheelSlot{})
	return value.(*wheelSlot)
}

// WheelForwardLock reports why the next forward move would be refused.
func WheelForwardLock(serial string) string {
	slot := wheelFor(serial)
	slot.Lock()
	defer slot.Unlock()
	return slot.hazard
}

// WheelCommand owns one robot's wheels across the HTTP and AI entry points.
type WheelCommand struct {
	slot   *wheelSlot
	ctx    context.Context
	cancel context.CancelFunc
	stop   motorStop
}

// BeginWheelCommand stops any active command before handing the wheels over.
func BeginWheelCommand(parent context.Context, serial string, forward bool, stop motorStop) (*WheelCommand, error) {
	slot := wheelFor(serial)
	slot.Lock()
	defer slot.Unlock()
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if forward && slot.hazard != "" {
		return nil, errors.New("cliff_lockout after " + slot.hazard)
	}
	if prev := slot.active; prev != nil {
		if err := prev.completeLocked(true); err != nil {
			return nil, err
		}
	}
	if slot.manualStop != nil {
		if err := stopOwnedMotion(slot.manualStop); err != nil {
			return nil, err
		}
		slot.manualStop = nil
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := &WheelCommand{slot: slot, ctx: ctx, cancel: cancel, stop: stop}
	slot.active, slot.latest = cmd, cmd
	return cmd, nil
}

func (c *WheelCommand) Context() context.Context { return c.ctx }

// Finish releases the command, stopping the robot only while it still owns the wheels.
func (c *WheelCommand) Finish(stop bool) error {
	c.slot.Lock()
	defer c.slot.Unlock()
	if c.slot.active != c {
		return nil
	}
	return c.completeLocked(stop)
}

// StopForHazard latches a lockout for forward moves, but only for the owner.
func (c *WheelCommand) StopForHazard(reason string) error {
	c.slot.Lock()
	defer c.slot.Unlock()
	if c.slot.active != c {
		return nil
	}
	c.slot.hazard = reason
	return c.completeLocked(true)
}

// ClearForwardLock records a successful clearing maneuver. A move that has
// already been replaced cannot clear a later command's lockout.
func (c *WheelCommand) ClearForwardLock() {
	c.slot.Lock()
	defer c.slot.Unlock()
	if c.slot.latest == c {
		c.slot.hazard = ""
	}
}

func (c *WheelCommand) completeLocked(stop bool) error {
	c.cancel()
	if stop {
		if err := stopOwnedMotion(c.stop); err != nil {
			return err
		}
	}
	c.slot.active = nil
	return nil
}

func stopOwnedMotion(stop motorStop) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return stop(ctx)
}

// DriveManualWheels keeps the dashboard's existing press-to-drive behavior
// while handing its ownership off to and from guarded commands.
func DriveManualWheels(ctx context.Context, serial string, moving, forward bool, stop motorStop, call func(context.Context) error) error {
	slot := wheelFor(serial)
	slot.Lock()
	defer slot.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if forward && slot.hazard != "" {
		return errors.New("cliff_lockout after " + slot.hazard)
	}
	if slot.active != nil {
		if err := slot.active.completeLocked(true); err != nil {
			return err
		}
	}
	slot.latest = nil
	if moving {
		// The command may reach the robot even if the RPC reply is lost.
		slot.manualStop = stop
	}
	if err := call(ctx); err != nil {
		if slot.manualStop != nil && stopOwnedMotion(slot.manualStop) == nil {
			slot.manualStop = nil
		}
		return err
	}
	if !moving {
		slot.manualStop = nil
	}
	return nil
}

// StopWheelCommand serializes an explicit stop with motion replacement.
func StopWheelCommand(ctx context.Context, serial string, stop motorStop) error {
	slot := wheelFor(serial)
	slot.Lock()
	defer slot.Unlock()
	if slot.active != nil {
		slot.active.cancel()
	}
	if err := stop(ctx); err != nil {
		return err
	}
	slot.active, slot.latest, slot.manualStop = nil, nil, nil
	return nil
}
