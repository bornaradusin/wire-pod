package botconn

import (
	"context"
	"testing"
)

func TestSDKActionTagsSkipReservedTagAfterWrap(t *testing.T) {
	sdkTags.Lock()
	previous := sdkTags.next
	sdkTags.next = lastSDKTag
	sdkTags.busy[firstSDKTag] = true
	sdkTags.Unlock()
	t.Cleanup(func() {
		sdkTags.Lock()
		sdkTags.next = previous
		delete(sdkTags.busy, firstSDKTag)
		sdkTags.Unlock()
	})
	for _, want := range []int32{lastSDKTag, firstSDKTag + 1} {
		if err := WithSDKActionTag(func(tag int32) error {
			if tag != want {
				t.Errorf("allocated tag %d, want %d", tag, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReplacedWheelOwnerCannotStopNewCommand(t *testing.T) {
	serial := t.Name()
	var stops int
	stop := func(context.Context) error { stops++; return nil }
	prior, err := BeginWheelCommand(context.Background(), serial, false, stop)
	if err != nil {
		t.Fatal(err)
	}
	current, err := BeginWheelCommand(context.Background(), serial, true, stop)
	if err != nil {
		t.Fatal(err)
	}
	if prior.Context().Err() == nil || current.Context().Err() != nil || stops != 1 {
		t.Fatal("replacement did not retire only the previous motion")
	}
	if err := prior.StopForHazard("late"); err != nil || stops != 1 || WheelForwardLock(serial) != "" {
		t.Fatal("replaced monitor interrupted the current motion")
	}
	if err := current.Finish(false); err != nil {
		t.Fatal(err)
	}
}

func TestManualAndGuardedWheelCommandsShareOwnership(t *testing.T) {
	ctx := context.Background()
	var stops, manualCalls int
	stop := func(context.Context) error { stops++; return nil }
	manual := func(context.Context) error { manualCalls++; return nil }
	guard, err := BeginWheelCommand(ctx, t.Name(), false, stop)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := DriveManualWheels(ctx, t.Name(), true, true, stop, manual); err != nil {
			t.Fatal(err)
		}
	}
	if guard.Context().Err() == nil || stops != 1 || manualCalls != 2 {
		t.Fatal("manual updates mishandled the prior guarded command")
	}
	current, err := BeginWheelCommand(ctx, t.Name(), true, stop)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Finish(false)
	if err := guard.Finish(true); err != nil || stops != 2 || current.Context().Err() != nil {
		t.Fatal("manual handover failed to protect the replacement")
	}
}
