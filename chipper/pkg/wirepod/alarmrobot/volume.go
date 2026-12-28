package alarmrobot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// His own sound and his voice play at the robot's volume, so a ring sets that and puts it back after. The
// old volume is on disk, so it also comes back if wire-pod restarts in the middle of an alarm.

const volumeRPC = 3 * time.Second

type volumeKeeper struct {
	mu    sync.Mutex
	path  string
	saved map[string]int32 // the volume from before the ring
	now   map[string]int32 // what the ring set
}

func newVolumeKeeper(path string) *volumeKeeper {
	k := &volumeKeeper{path: path, saved: map[string]int32{}, now: map[string]int32{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &k.saved)
	}
	return k
}

func volumePath() string { return filepath.Join(vars.JdocsDir, "alarmVolume.json") }

func (k *volumeKeeper) writeLocked() error {
	b, err := json.Marshal(k.saved)
	if err != nil {
		return err
	}
	return vars.WriteFileAtomic(k.path, b, 0o600)
}

// ringAt sets the volume for a ring. step is 1-5.
func (k *volumeKeeper) ringAt(ctx context.Context, robot *vector.Vector, esn string, step int32) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.now[esn] == step {
		return nil
	}
	if _, ok := k.saved[esn]; !ok {
		old, err := readVolume(ctx, robot)
		if err != nil {
			return err
		}
		k.saved[esn] = old
		if err = k.writeLocked(); err != nil {
			delete(k.saved, esn)
			return err
		}
	}
	if err := setVolume(ctx, robot, step); err != nil {
		return err
	}
	k.now[esn] = step
	return nil
}

// restore puts the old volume back, and keeps trying for a while if he can't be reached.
func (k *volumeKeeper) restore(esn string) {
	for try := 0; ; try++ {
		done, err := k.restoreOnce(esn)
		if done {
			return
		}
		if try == 20 {
			logger.Println("alarms: could not put back the volume of " + esn + ": " + err.Error())
			return
		}
		time.Sleep(min(time.Duration(try+1)*3*time.Second, time.Minute))
	}
}

func (k *volumeKeeper) restoreOnce(esn string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	old, ok := k.saved[esn]
	if !ok {
		return true, nil
	}
	robot, err := botconn.Get(esn)
	if err != nil {
		return false, err
	}
	if err = setVolume(context.Background(), robot, old); err != nil {
		return false, err
	}
	delete(k.saved, esn)
	delete(k.now, esn)
	return true, k.writeLocked()
}

func (k *volumeKeeper) pending() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []string
	for esn := range k.saved {
		out = append(out, esn)
	}
	return out
}

func readVolume(ctx context.Context, robot *vector.Vector) (int32, error) {
	ctx, cancel := context.WithTimeout(ctx, volumeRPC)
	defer cancel()
	resp, err := robot.Conn.PullJdocs(ctx, &vectorpb.PullJdocsRequest{JdocTypes: []vectorpb.JdocType{vectorpb.JdocType_ROBOT_SETTINGS}})
	if err != nil {
		return 0, err
	}
	for _, d := range resp.GetNamedJdocs() {
		var s struct {
			Volume *int32 `json:"master_volume"`
		}
		if json.Unmarshal([]byte(d.GetDoc().GetJsonDoc()), &s) == nil && s.Volume != nil && *s.Volume >= 0 && *s.Volume <= 5 {
			return *s.Volume, nil
		}
	}
	return 0, errors.New("could not read the robot's volume")
}

func setVolume(ctx context.Context, robot *vector.Vector, step int32) error {
	ctx, cancel := context.WithTimeout(ctx, volumeRPC)
	defer cancel()
	resp, err := robot.Conn.UpdateSettings(ctx, &vectorpb.UpdateSettingsRequest{Settings: &vectorpb.RobotSettingsConfig{
		OneofMasterVolume: &vectorpb.RobotSettingsConfig_MasterVolume{MasterVolume: vectorpb.Volume(step)}}})
	if err != nil {
		return err
	}
	if resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		return errors.New("the robot did not take the volume")
	}
	return nil
}
