package sdkapp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

var bcRegainDelay = time.Second

const (
	bcGrantWaitTimeout       = 6 * time.Second
	bcPriorityOverride       = "override_behaviors"
	bcPriorityReserve        = "reserve"
	bcPriorityReserveControl = "reserve_control"
)

type bcControlStream interface {
	Send(*vectorpb.BehaviorControlRequest) error
	Recv() (*vectorpb.BehaviorControlResponse, error)
}

type bcStreamOpener func(context.Context) (bcControlStream, error)

func bcPriority(priority string) vectorpb.ControlRequest_Priority {
	trimmed := strings.TrimSpace(priority)
	if strings.EqualFold(trimmed, bcPriorityOverride) {
		return vectorpb.ControlRequest_OVERRIDE_BEHAVIORS
	}
	if strings.EqualFold(trimmed, bcPriorityReserve) || strings.EqualFold(trimmed, bcPriorityReserveControl) {
		return vectorpb.ControlRequest_RESERVE_CONTROL
	}
	return vectorpb.ControlRequest_DEFAULT
}

func assumeBehaviorControl(robot *Robot, priority string) {
	if robot == nil || robot.Vector == nil {
		logger.Println("Behavior control error: no active robot connection")
		return
	}
	release, done, _ := robot.bc.start(robot.Ctx)
	go holdBehaviorControl(robot, bcPriority(priority), release, done)
}

func assumeBehaviorControlWait(reqCtx context.Context, robot *Robot, priority string, timeout time.Duration) error {
	if robot == nil || robot.Vector == nil {
		return errors.New("behavior control: no active robot connection")
	}
	return assumeControlWithOpener(reqCtx, &robot.bc, robot.Ctx, priority, timeout,
		func(ctx context.Context) (bcControlStream, error) {
			return robot.Vector.Conn.BehaviorControl(ctx)
		})
}

func assumeControlWithOpener(reqCtx context.Context, task *robotTask, parent context.Context,
	priority string, timeout time.Duration, open bcStreamOpener) error {
	if task == nil || open == nil {
		return errors.New("behavior control: invalid task or stream opener")
	}
	if timeout <= 0 {
		timeout = bcGrantWaitTimeout
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	if parent == nil {
		parent = context.Background()
	}
	grantCh := make(chan error, 1)
	notify := func(err error) {
		select {
		case grantCh <- err:
		default:
		}
	}
	release, done, _ := task.start(parent)
	go holdBehaviorControlWithNotify(parent, release, open, bcPriority(priority), done, notify)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-grantCh:
		if err != nil {
			done()
			return err
		}
		if release.Err() != nil {
			return release.Err()
		}
		return nil
	case <-reqCtx.Done():
		done()
		return reqCtx.Err()
	case <-timer.C:
		done()
		return errors.New("timed out waiting for behavior control grant")
	}
}

func releaseBehaviorControl(robot *Robot) {
	if robot != nil {
		robot.bc.stop()
	}
}

func holdBehaviorControl(robot *Robot, prio vectorpb.ControlRequest_Priority, release context.Context, done func()) {
	holdBehaviorControlWithNotify(robot.Ctx, release,
		func(ctx context.Context) (bcControlStream, error) {
			return robot.Vector.Conn.BehaviorControl(ctx)
		}, prio, done, nil)
}

func sendControlRelease(stream bcControlStream, streamCtx context.Context) {
	err := stream.Send(controlRelease())
	if err != nil && streamCtx.Err() == nil {
		logger.Println("Behavior control release error: ", err)
	}
}

func holdBehaviorControlWithNotify(parent, release context.Context, open bcStreamOpener,
	prio vectorpb.ControlRequest_Priority, done func(), onGrant func(error)) {
	defer done()
	notified := false
	notify := func(err error) {
		if !notified && onGrant != nil {
			notified = true
			onGrant(err)
		}
	}
	if parent == nil {
		parent = context.Background()
	}
	streamCtx, cancel := context.WithCancel(parent)
	defer cancel()
	stream, err := open(streamCtx)
	if err != nil {
		notify(err)
		logger.Println("Behavior control error: ", err)
		return
	}
	err = stream.Send(controlRequest(prio))
	if err != nil {
		notify(err)
		logger.Println("Behavior control error: ", err)
		return
	}
	responses := make(chan *vectorpb.BehaviorControlResponse, 1)
	recvErr := make(chan error, 1)
	go func() {
		for {
			resp, err := stream.Recv()
			if err != nil {
				select {
				case recvErr <- err:
				case <-streamCtx.Done():
				}
				return
			}
			select {
			case responses <- resp:
			case <-streamCtx.Done():
				return
			}
		}
	}()
	var regain <-chan time.Time
	for {
		select {
		case <-release.Done():
			notify(errors.New("behavior control released before grant"))
			sendControlRelease(stream, streamCtx)
			return
		case err := <-recvErr:
			notify(err)
			return
		case resp := <-responses:
			if resp != nil && resp.GetControlGrantedResponse() != nil {
				regain = nil
				notify(nil)
			}
			if resp != nil && resp.GetControlLostEvent() != nil && regain == nil {
				regain = time.After(bcRegainDelay)
			}
		case <-regain:
			regain = nil
			if release.Err() != nil {
				continue
			}
			if err := stream.Send(controlRequest(prio)); err != nil {
				notify(err)
				return
			}
		}
	}
}

func controlRequest(p vectorpb.ControlRequest_Priority) *vectorpb.BehaviorControlRequest {
	return &vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRequest{ControlRequest: &vectorpb.ControlRequest{Priority: p}}}
}
func controlRelease() *vectorpb.BehaviorControlRequest {
	return &vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRelease{ControlRelease: &vectorpb.ControlRelease{}}}
}
