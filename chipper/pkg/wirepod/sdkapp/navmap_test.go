package sdkapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"google.golang.org/grpc"
)

func quad(depth uint32, c vectorpb.NavNodeContentType) *vectorpb.NavMapQuadInfo {
	return &vectorpb.NavMapQuadInfo{Depth: depth, Content: c}
}

const (
	navUnknown = vectorpb.NavNodeContentType_NAV_NODE_UNKNOWN
	navFloor   = vectorpb.NavNodeContentType_NAV_NODE_CLEAR_OF_OBSTACLE
	navCliff   = vectorpb.NavNodeContentType_NAV_NODE_CLIFF
)

func TestNavCellsUnpacksTheQuadTree(t *testing.T) {
	info := &vectorpb.NavMapInfo{RootDepth: 2, RootSizeMm: 400, RootCenterX: 100, RootCenterY: -100}
	got := navCells(info, []*vectorpb.NavMapQuadInfo{
		quad(1, navFloor),                                                              // +x +y quarter
		quad(0, navUnknown), quad(0, navCliff), quad(0, navFloor), quad(0, navUnknown), // +x -y, in four
		quad(1, navUnknown), quad(1, navCliff), // -x +y, -x -y
	})
	want := [][4]float64{{200, 0, 200, 1}, {250, -250, 100, 7}, {150, -150, 100, 1}, {0, -200, 200, 7}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNavCellsSurvivesBrokenMaps(t *testing.T) {
	for name, m := range map[string]*vectorpb.NavMapFeedResponse{
		"empty":     {},
		"cut short": {MapInfo: &vectorpb.NavMapInfo{RootDepth: 8, RootSizeMm: 100}, QuadInfos: []*vectorpb.NavMapQuadInfo{quad(0, navFloor)}},
		"too deep":  {MapInfo: &vectorpb.NavMapInfo{RootDepth: 1 << 30}, QuadInfos: []*vectorpb.NavMapQuadInfo{quad(0, navFloor)}},
		"negative":  {MapInfo: &vectorpb.NavMapInfo{RootDepth: -1}, QuadInfos: []*vectorpb.NavMapQuadInfo{quad(0, navFloor)}},
	} {
		if cells := navCells(m.GetMapInfo(), m.GetQuadInfos()); cells == nil || len(cells) > 1 {
			t.Errorf("%s: %v", name, cells)
		}
	}
}

func navState(x, y float32, origin uint32) *vectorpb.RobotState {
	return &vectorpb.RobotState{Pose: &vectorpb.PoseStruct{X: x, Y: y, OriginId: origin}, PoseAngleRad: 1.5}
}

func TestNavPathFollowsHimWithinOneFrame(t *testing.T) {
	n := &navWatch{mapped: make(chan struct{})}
	n.setMap(&vectorpb.NavMapFeedResponse{OriginId: 1})
	for _, x := range []float32{0, 5, 30, 35, 60} {
		n.setState(navState(x, 0, 1))
	}
	p := n.payload(-1)
	if !reflect.DeepEqual(p["path"], [][2]float64{{0, 0}, {30, 0}, {60, 0}}) || p["pose"] != [3]float64{60, 0, 1.5} {
		t.Fatalf("%v", p)
	}
	n.setState(navState(900, 0, 2)) // picked up: the new frame doesn't fit the old map
	if p = n.payload(-1); p["pose"] != nil || len(p["path"].([][2]float64)) != 0 {
		t.Fatalf("drew a position from another frame: %v", p)
	}
	n.setMap(&vectorpb.NavMapFeedResponse{OriginId: 2})
	if p = n.payload(-1); !reflect.DeepEqual(p["path"], [][2]float64{{900, 0}}) {
		t.Fatalf("%v", p)
	}
	for i := 0; i < 3*navPathMax; i++ {
		n.setState(navState(float32(900+i*25), 0, 2))
	}
	path := n.payload(-1)["path"].([][2]float64)
	if len(path) > navPathMax || path[0] != [2]float64{900, 0} {
		t.Fatalf("%d points from %v", len(path), path[0])
	}
}

type navSource struct {
	vectorpb.ExternalInterfaceClient
	maps, live atomic.Int32
	silent     bool
}

type navFeed struct {
	vectorpb.ExternalInterface_NavMapFeedClient
	ctx  context.Context
	from *navSource
}

func (f *navFeed) Recv() (*vectorpb.NavMapFeedResponse, error) {
	if f.from.maps.Add(1) == 1 && !f.from.silent {
		return &vectorpb.NavMapFeedResponse{OriginId: 3, MapInfo: &vectorpb.NavMapInfo{RootSizeMm: 80}, QuadInfos: []*vectorpb.NavMapQuadInfo{quad(0, navFloor)}}, nil
	}
	<-f.ctx.Done()
	f.from.live.Add(-1)
	return nil, f.ctx.Err()
}

type navEvents struct {
	vectorpb.ExternalInterface_EventStreamClient
	ctx  context.Context
	from *navSource
}

func (f *navEvents) Recv() (*vectorpb.EventResponse, error) {
	<-f.ctx.Done()
	f.from.live.Add(-1)
	return nil, f.ctx.Err()
}

func (s *navSource) NavMapFeed(ctx context.Context, _ *vectorpb.NavMapFeedRequest, _ ...grpc.CallOption) (vectorpb.ExternalInterface_NavMapFeedClient, error) {
	s.live.Add(1)
	return &navFeed{ctx: ctx, from: s}, nil
}

func (s *navSource) EventStream(ctx context.Context, _ *vectorpb.EventRequest, _ ...grpc.CallOption) (vectorpb.ExternalInterface_EventStreamClient, error) {
	s.live.Add(1)
	return &navEvents{ctx: ctx, from: s}, nil
}

func TestNavMapIsSharedAndClosedWhenNobodyLooks(t *testing.T) {
	src := &navSource{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	robot := &Robot{Ctx: ctx, Vector: &vector.Vector{Conn: src}}
	ask := func(since string) map[string]any {
		rec := httptest.NewRecorder()
		serveNavMap(ctx, rec, robot, since)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(rec.Body.String())
		}
		return out
	}
	first := ask("")
	if out := first; !reflect.DeepEqual(out["cells"], []any{[]any{0.0, 0.0, 80.0, 1.0}}) {
		t.Fatalf("%v", out)
	}
	if out := ask(strconv.FormatInt(int64(first["seq"].(float64)), 10)); out["cells"] != nil {
		t.Fatalf("sent the same map twice: %v", out)
	}
	if got := src.live.Load(); got != 2 {
		t.Fatalf("%d streams for two requests, want one map feed and one state stream", got)
	}
	robot.navMu.Lock()
	n := robot.nav
	robot.navMu.Unlock()
	n.mu.Lock()
	n.asked = time.Now().Add(-navMapIdle - time.Second)
	n.mu.Unlock()
	for end := time.Now().Add(5 * time.Second); src.live.Load() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still reading from the robot after the page closed")
		}
	}
	src.maps.Store(0) // opened again: a new watch must not pass for the old map
	if out := ask(strconv.FormatInt(int64(first["seq"].(float64)), 10)); out["cells"] == nil {
		t.Fatalf("the page would keep the old map: %v", out)
	}
}

func TestNavMapAnswersWhenHeSendsNone(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	rec := httptest.NewRecorder()
	serveNavMap(ctx, rec, &Robot{Ctx: ctx, Vector: &vector.Vector{Conn: &navSource{silent: true}}}, "")
	if rec.Code != http.StatusBadGateway {
		t.Fatal(rec.Code)
	}
}

func TestNavMapRejectsWritesBeforeConnecting(t *testing.T) {
	rec := httptest.NewRecorder()
	navMapHandler(rec, httptest.NewRequest(http.MethodPost, "/api-sdk/nav_map", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("unexpected status %d", rec.Code)
	}
}
