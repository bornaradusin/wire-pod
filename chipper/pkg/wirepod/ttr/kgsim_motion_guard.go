package wirepod_ttr

// The firmware retains its own safety reactions. The pod also watches
// robot_state during wheel moves and stops on a cliff, fall, pickup, or
// event-stream failure. An initial cliff report permits a small retreat.

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

const (
	LLMCliffClearTurnDeg = 45.0
	// llmWatchMaxStates bounds one watch: robot_state arrives at about 30 Hz
	// and no LLM motion is allowed more than 8 s, so a watch reads at most
	// about 240 states.
	llmWatchMaxStates = 2000
)

// RobotStateRecv returns the next robot state from a stream.
type RobotStateRecv func() (*vectorpb.RobotState, error)

// motionHazard names the state that makes wheel motion unsafe, or "".
func motionHazard(st *vectorpb.RobotState) string {
	if st == nil {
		return ""
	}
	switch {
	case st.Status&robotStatusFalling != 0:
		return "falling"
	case st.Status&robotStatusPickedUp != 0:
		return "picked_up"
	case st.Status&robotStatusCliffDetected != 0:
		return "cliff_detected"
	}
	return ""
}

// recvFresh is recv with a limit: robot_state comes about 30 times a second, so a second without one means
// nobody is watching the edge any more.
func recvFresh(ctx context.Context, recv RobotStateRecv) (*vectorpb.RobotState, error) {
	type result struct {
		st  *vectorpb.RobotState
		err error
	}
	got := make(chan result, 1)
	go func() {
		st, err := recv()
		got <- result{st, err}
	}()
	timer := time.NewTimer(llmStateMaxAge)
	defer timer.Stop()
	select {
	case r := <-got:
		return r.st, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("robot_state is late")
	}
}

// watchForHazard reads states until ctx ends. On a hazard, or if the stream
// fails while the move is still running, it stops the motors once and says
// why. fromCliff ignores the cliff report until it has cleared once.
func watchForHazard(ctx context.Context, cancelReceive context.CancelFunc, recv RobotStateRecv, fromCliff bool) string {
	for i := 0; i < llmWatchMaxStates; i++ {
		st, err := botconn.ReadFreshRobotState(cancelReceive, recv)
		if err != nil || st == nil {
			if ctx.Err() != nil {
				return ""
			}
			return "robot_state_lost"
		}
		h := motionHazard(st)
		if fromCliff {
			if h == "cliff_detected" {
				continue
			}
			if h == "" {
				fromCliff = false
			}
		}
		if h != "" {
			return h
		}
	}
	return "watch_limit"
}

func stopForHazard(stop func() error, reason string) {
	if err := stop(); err != nil {
		logger.Println("LLM motion: stop after " + reason + " failed: " + err.Error())
		return
	}
	logger.Println("LLM motion: stopped motors: " + reason)
}

// guardedWheelMove runs move while watching for a hazard. forward moves are
// refused while the robot is locked out; clears says whether a hazard-free
// finish lifts the lockout; fromCliff marks a back-up that starts on a cliff.
func guardedWheelMove(backend MotionBackend, name string, forward, clears, fromCliff bool, move func(context.Context) error) error {
	key := backend.RobotKey()
	parent := motionParent(backend)
	wheel, err := botconn.BeginWheelCommand(parent, key, forward, backend.StopAllMotors)
	if err != nil {
		return err
	}
	wctx, cancelWatch := context.WithCancel(wheel.Context())
	defer cancelWatch()
	streamCtx, cancelReceive := context.WithCancel(wctx)
	defer cancelReceive()
	recv, err := backend.WatchRobotState(streamCtx)
	if err != nil {
		_ = wheel.Finish(false)
		logger.Println(name + " refused (cannot watch robot_state): " + err.Error())
		return fmt.Errorf("%s refused: cannot watch robot_state: %w", name, err)
	}
	hazardCh := make(chan string, 1)
	go func() {
		h := watchForHazard(wctx, cancelReceive, recv, fromCliff)
		if h != "" {
			stopForHazard(func() error { return wheel.StopForHazard(h) }, h)
		}
		hazardCh <- h
	}()
	moveErr := move(wheel.Context())
	cancelWatch()
	if hazard := <-hazardCh; hazard != "" {
		return fmt.Errorf("%s stopped: %s", name, hazard)
	}
	if moveErr != nil {
		_ = wheel.Finish(true)
		return moveErr
	}
	_ = wheel.Finish(false)
	if clears {
		wheel.ClearForwardLock()
	}
	return nil
}

func turnClearsLock(deg float64) bool {
	return math.Abs(deg) >= LLMCliffClearTurnDeg
}
