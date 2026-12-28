package sdkapp

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

func sampleRobotState(ctx context.Context, conn vectorpb.ExternalInterfaceClient, clientID string) (*vectorpb.RobotState, error) {
	stream, err := conn.EventStream(ctx, &vectorpb.EventRequest{
		ListType:     &vectorpb.EventRequest_WhiteList{WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}}},
		ConnectionId: clientID,
	})
	if err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		msg, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		if state := msg.GetEvent().GetRobotState(); state != nil {
			return state, nil
		}
	}
	return nil, ctx.Err()
}

// getRobotWithin is getRobot with a limit; a connection still being made carries on for the next request.
func getRobotWithin(ctx context.Context, serial string) (*Robot, error) {
	type result struct {
		robot *Robot
		err   error
	}
	got := make(chan result, 1)
	go func() {
		robot, err := getRobot(serial)
		got <- result{robot, err}
	}()
	select {
	case r := <-got:
		return r.robot, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func robotStatePayload(esn string, state *vectorpb.RobotState) map[string]any {
	status := state.GetStatus()
	has := func(flag vectorpb.RobotStatus) bool { return status&uint32(flag) != 0 }
	return map[string]any{
		"ok":             true,
		"serial":         esn,
		"status":         status,
		"asleep":         has(vectorpb.RobotStatus_ROBOT_STATUS_CALM_POWER_MODE),
		"on_charger":     has(vectorpb.RobotStatus_ROBOT_STATUS_IS_ON_CHARGER),
		"charging":       has(vectorpb.RobotStatus_ROBOT_STATUS_IS_CHARGING),
		"picked_up":      has(vectorpb.RobotStatus_ROBOT_STATUS_IS_PICKED_UP),
		"being_held":     has(vectorpb.RobotStatus_ROBOT_STATUS_IS_BEING_HELD),
		"button_pressed": has(vectorpb.RobotStatus_ROBOT_STATUS_IS_BUTTON_PRESSED),
		"moving":         has(vectorpb.RobotStatus_ROBOT_STATUS_IS_MOVING),
		"animating":      has(vectorpb.RobotStatus_ROBOT_STATUS_IS_ANIMATING),
		"cliff_detected": has(vectorpb.RobotStatus_ROBOT_STATUS_CLIFF_DETECTED),
	}
}

func robotStateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	robot, err := getRobotWithin(ctx, r.URL.Query().Get("serial"))
	if err != nil {
		http.Error(w, "robot connection unavailable", http.StatusBadGateway)
		return
	}
	state, err := sampleRobotState(ctx, robot.Vector.Conn, "wirepod-sdk-state")
	if err != nil {
		http.Error(w, "robot state unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(robotStatePayload(robot.ESN, state))
}
