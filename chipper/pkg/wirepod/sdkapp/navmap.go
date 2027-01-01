package sdkapp

// The Map tab on the robot page: the map Vector draws for himself while he drives, and the way he went.
//
//	GET /api-sdk/nav_map?serial=ESN[&since=N]
//
// Read only: nothing here takes behaviour control or moves him. wire-pod reads his map and position only while
// someone has the tab open.

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

const (
	navMapFrequency = 0.5 // maps a second
	navMapIdle      = 20 * time.Second
	navMapFirst     = 6 * time.Second
	navMapMaxDepth  = 16
	navPathStep     = 20.0 // mm between points of his path
	navPathMax      = 4000
	navPoseMaxAge   = 3 * time.Second
)

// navWatch follows one robot while the page keeps asking.
type navWatch struct {
	ctx    context.Context
	cancel context.CancelFunc
	mapped chan struct{} // closed by the first map

	mu      sync.Mutex
	asked   time.Time
	seq     int64 // rises with every map, also across watches, so the page can say which one it has
	got     bool
	origin  uint32 // the coordinate frame; he starts a new one when he is picked up
	cells   [][4]float64
	poseIn  uint32
	pose    [3]float64
	poseAt  time.Time
	path    [][2]float64
	updated time.Time
}

// navCells turns the quad tree into squares: middle x, middle y, size (mm) and what he found there. The robot
// sends the leaves in order, each with its height in the tree.
func navCells(info *vectorpb.NavMapInfo, quads []*vectorpb.NavMapQuadInfo) [][4]float64 {
	cells := [][4]float64{}
	root := int(info.GetRootDepth())
	if info == nil || root < 0 || root > navMapMaxDepth {
		return cells
	}
	next := 0
	var walk func(x, y, size float64, depth int)
	walk = func(x, y, size float64, depth int) {
		if next >= len(quads) {
			return
		}
		q := quads[next]
		if int(q.GetDepth()) >= depth {
			next++
			if c := q.GetContent(); c != vectorpb.NavNodeContentType_NAV_NODE_UNKNOWN {
				cells = append(cells, [4]float64{math.Round(x), math.Round(y), math.Round(size*10) / 10, float64(c)})
			}
			return
		}
		half, off := size/2, size/4
		walk(x+off, y+off, half, depth-1)
		walk(x+off, y-off, half, depth-1)
		walk(x-off, y+off, half, depth-1)
		walk(x-off, y-off, half, depth-1)
	}
	walk(float64(info.GetRootCenterX()), float64(info.GetRootCenterY()), float64(info.GetRootSizeMm()), root)
	return cells
}

func (n *navWatch) setMap(m *vectorpb.NavMapFeedResponse) {
	cells := navCells(m.GetMapInfo(), m.GetQuadInfos())
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.got {
		n.got = true
		close(n.mapped)
	}
	n.seq = max(n.seq+1, time.Now().UnixMilli())
	n.origin, n.cells, n.updated = m.GetOriginId(), cells, time.Now()
}

func (n *navWatch) setState(s *vectorpb.RobotState) {
	p := s.GetPose()
	if p == nil {
		return
	}
	at := [2]float64{math.Round(float64(p.GetX())), math.Round(float64(p.GetY()))}
	n.mu.Lock()
	defer n.mu.Unlock()
	if p.GetOriginId() != n.poseIn {
		n.poseIn, n.path = p.GetOriginId(), nil // the old points mean nothing in the new frame
	}
	n.pose = [3]float64{at[0], at[1], math.Round(float64(s.GetPoseAngleRad())*1000) / 1000}
	n.poseAt = time.Now()
	if last := len(n.path) - 1; last >= 0 && math.Hypot(n.path[last][0]-at[0], n.path[last][1]-at[1]) < navPathStep {
		return
	}
	if len(n.path) >= navPathMax { // keep the whole way, with fewer points
		kept := n.path[:0]
		for i := 0; i < len(n.path); i += 2 {
			kept = append(kept, n.path[i])
		}
		n.path = kept
	}
	n.path = append(n.path, at)
}

func (n *navWatch) payload(since int64) map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]any{"seq": n.seq, "origin": n.origin, "age": math.Round(time.Since(n.updated).Seconds()), "pose": nil, "path": [][2]float64{}}
	if since != n.seq {
		out["cells"] = n.cells
	}
	if n.poseIn == n.origin {
		out["path"] = append([][2]float64{}, n.path...)
		if time.Since(n.poseAt) < navPoseMaxAge {
			out["pose"] = n.pose
		}
	}
	return out
}

func (n *navWatch) idle() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return time.Since(n.asked) > navMapIdle
}

func (n *navWatch) followMap(ctx context.Context, conn vectorpb.ExternalInterfaceClient) {
	feed, err := conn.NavMapFeed(ctx, &vectorpb.NavMapFeedRequest{Frequency: navMapFrequency})
	for err == nil {
		var m *vectorpb.NavMapFeedResponse
		if m, err = feed.Recv(); err == nil {
			n.setMap(m)
		}
	}
}

func (n *navWatch) followState(ctx context.Context, conn vectorpb.ExternalInterfaceClient) {
	stream, err := conn.EventStream(ctx, &vectorpb.EventRequest{
		ListType:     &vectorpb.EventRequest_WhiteList{WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}}},
		ConnectionId: "wirepod-map",
	})
	for err == nil {
		var m *vectorpb.EventResponse
		if m, err = stream.Recv(); err == nil {
			if s := m.GetEvent().GetRobotState(); s != nil {
				n.setState(s)
			}
		}
	}
}

// run ends when either stream does, or when nobody asked for a while.
func (n *navWatch) run(conn vectorpb.ExternalInterfaceClient) {
	defer n.cancel()
	go func() { defer n.cancel(); n.followMap(n.ctx, conn) }()
	go func() { defer n.cancel(); n.followState(n.ctx, conn) }()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-n.ctx.Done():
			return
		case <-t.C:
			if n.idle() {
				return
			}
		}
	}
}

// watchNav returns the watch in progress, or starts one.
func (r *Robot) watchNav() *navWatch {
	r.navMu.Lock()
	defer r.navMu.Unlock()
	if r.nav == nil || r.nav.ctx.Err() != nil {
		ctx, cancel := context.WithCancel(r.Ctx)
		n := &navWatch{ctx: ctx, cancel: cancel, asked: time.Now(), mapped: make(chan struct{})}
		r.nav = n
		go func() {
			n.run(r.Vector.Conn)
			r.navMu.Lock()
			if r.nav == n {
				r.nav = nil
			}
			r.navMu.Unlock()
		}()
	}
	r.nav.mu.Lock()
	r.nav.asked = time.Now()
	r.nav.mu.Unlock()
	return r.nav
}

func navMapHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), navMapFirst)
	defer cancel()
	robot, err := getRobotWithin(ctx, r.URL.Query().Get("serial"))
	if err != nil {
		http.Error(w, "error: robot connection unavailable", http.StatusBadGateway)
		return
	}
	serveNavMap(ctx, w, robot, r.URL.Query().Get("since"))
}

func serveNavMap(ctx context.Context, w http.ResponseWriter, robot *Robot, since string) {
	n := robot.watchNav()
	select {
	case <-n.mapped:
	case <-n.ctx.Done():
		http.Error(w, "error: the connection to him dropped", http.StatusBadGateway)
		return
	case <-ctx.Done():
		http.Error(w, "error: he sent no map", http.StatusBadGateway)
		return
	}
	have, err := strconv.ParseInt(since, 10, 64)
	if err != nil {
		have = -1
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(n.payload(have))
}
