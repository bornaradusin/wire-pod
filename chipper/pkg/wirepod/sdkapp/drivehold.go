package sdkapp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

// Driving from the robot page: the page repeats "drive" while a button is held, and he stops by himself when
// the repeats stop (lost Wi-Fi, a closed page), when he is picked up, falls or reaches an edge, or when his
// state stops arriving. Walls don't stop him: the person driving sees them.

const (
	driveHoldFor     = 1200 * time.Millisecond // the page repeats every 400 ms
	driveStateMaxAge = botconn.RobotStateFreshness
	driveFirstState  = 1500 * time.Millisecond
)

type driveHold struct {
	mu     sync.Mutex
	wheel  *botconn.WheelCommand // nil: not driving. Its context ends when something else takes the wheels.
	lw, rw float64
	until  time.Time
	status uint32
}

var driveHolds sync.Map // robot serial -> *driveHold

func driveHoldOf(esn string) *driveHold {
	d, _ := driveHolds.LoadOrStore(strings.ToLower(strings.TrimSpace(esn)), &driveHold{})
	return d.(*driveHold)
}

func driveBlocked(status uint32, lw, rw float64) string {
	switch {
	case status&sdkStatusPickedUp != 0:
		return "he is picked up"
	case status&sdkStatusFalling != 0:
		return "he is falling"
	case status&sdkStatusCliffDetected != 0 && (lw > 0 || rw > 0):
		return "he is at an edge, drive back first"
	}
	return ""
}

// drive sets the wheels and keeps them going until the time runs out. 0, 0 stops.
func (d *driveHold) drive(ctx context.Context, client SDKMotionClient, esn string, lw, rw float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if lw == 0 && rw == 0 {
		if d.wheel != nil && d.wheel.Finish(true) == nil && driveBlocked(d.status, 1, 1) == "" {
			d.wheel.ClearForwardLock() // someone drove him to a safe place
		}
		d.wheel = nil
		return botconn.StopWheelCommand(ctx, esn, client.StopAllMotors)
	}
	if d.wheel == nil || d.wheel.Context().Err() != nil {
		streamer, ok := client.(sdkStateStreamer)
		if !ok {
			return errors.New("his sensors can't be read")
		}
		wctx, cancel := context.WithCancel(context.Background())
		next, err := openDriveStates(wctx, streamer)
		if err != nil {
			cancel()
			return errors.New("his sensors can't be read: " + err.Error())
		}
		st := next(driveFirstState)
		if st == nil {
			cancel()
			return errors.New("his sensors don't answer")
		}
		d.status = st.GetStatus()
		if why := driveBlocked(d.status, lw, rw); why != "" {
			cancel()
			return errors.New(why)
		}
		wheel, err := botconn.BeginWheelCommand(context.Background(), esn, false, client.StopAllMotors)
		if err != nil {
			cancel()
			return err
		}
		d.wheel = wheel
		go d.watch(wheel, next, cancel, esn)
	} else if why := driveBlocked(d.status, lw, rw); why != "" {
		return errors.New(why)
	}
	d.until = time.Now().Add(driveHoldFor)
	d.lw, d.rw = lw, rw
	if err := client.DriveWheels(ctx, &vectorpb.DriveWheelsRequest{LeftWheelMmps: float32(lw), RightWheelMmps: float32(rw),
		LeftWheelMmps2: float32(lw), RightWheelMmps2: float32(rw)}); err != nil {
		d.wheel.Finish(true)
		d.wheel = nil
		return err
	}
	return nil
}

// openDriveStates reads his state; the returned function gives the next one, or nil if none came in time.
func openDriveStates(ctx context.Context, s sdkStateStreamer) (func(time.Duration) *vectorpb.RobotState, error) {
	recv, err := s.OpenRobotStateStream(ctx)
	if err != nil {
		return nil, err
	}
	states := make(chan *vectorpb.RobotState, 1)
	go func() {
		defer close(states)
		for ctx.Err() == nil {
			st, err := recv()
			if err != nil {
				return
			}
			if st == nil {
				continue
			}
			select {
			case states <- st:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func(limit time.Duration) *vectorpb.RobotState {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		select {
		case st := <-states:
			return st
		case <-timer.C:
			return nil
		}
	}, nil
}

func (d *driveHold) watch(wheel *botconn.WheelCommand, next func(time.Duration) *vectorpb.RobotState, cancel func(), esn string) {
	defer cancel()
	for {
		st := next(driveStateMaxAge)
		d.mu.Lock()
		if d.wheel != wheel || wheel.Context().Err() != nil {
			d.mu.Unlock()
			return
		}
		why := ""
		switch {
		case st == nil:
			why = "his sensors stopped answering"
		case time.Now().After(d.until):
			why = "nothing more from the page"
		default:
			d.status = st.GetStatus()
			why = driveBlocked(d.status, d.lw, d.rw)
		}
		if why != "" {
			wheel.Finish(true)
			d.wheel = nil
			d.mu.Unlock()
			logger.Println("Driving " + esn + " stopped: " + why)
			return
		}
		d.mu.Unlock()
	}
}

// POST /api-sdk/drive?serial=ESN&lw=&rw= (mm/s, -200 to 200; 0 and 0 stops)
func driveHandler(w http.ResponseWriter, r *http.Request, robot *Robot) {
	lw, err1 := strconv.ParseFloat(r.FormValue("lw"), 64)
	rw, err2 := strconv.ParseFloat(r.FormValue("rw"), 64)
	if err1 != nil || err2 != nil || math.IsNaN(lw+rw) {
		fmt.Fprint(w, "error: invalid wheel speeds")
		return
	}
	ctx, cancel := context.WithTimeout(robot.Ctx, 3*time.Second) // not the page's: a stop must arrive even when it closes
	defer cancel()
	lw, rw = clampSDKFloat(lw, sdkMinWheelMmps, sdkMaxWheelMmps), clampSDKFloat(rw, sdkMinWheelMmps, sdkMaxWheelMmps)
	if err := driveHoldOf(robot.ESN).drive(ctx, liveSDKMotionClient{robotObj: robot}, robot.ESN, lw, rw); err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	fmt.Fprint(w, "success")
}
