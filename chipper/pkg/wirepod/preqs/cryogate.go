package processreqs

import (
	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/sdkapp"
	ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

var isCryoMuted = sdkapp.IsCryoMuted

func dropIfCryoMutedIntent(req *vtt.IntentRequest) bool {
	if !isCryoMuted(req.Device) {
		return false
	}
	logger.Println("Bot " + req.Device + " Cryosleep muted; dropping intent")
	ttr.IntentPass(req, "intent_system_noaudio", "", map[string]string{}, false)
	return true
}

func dropIfCryoMutedIntentGraph(req *vtt.IntentGraphRequest) bool {
	if !isCryoMuted(req.Device) {
		return false
	}
	logger.Println("Bot " + req.Device + " Cryosleep muted; dropping intent graph")
	ttr.IntentPass(req, "intent_system_noaudio", "", map[string]string{}, false)
	return true
}

func dropIfCryoMutedKG(req *vtt.KnowledgeGraphRequest) bool {
	if !isCryoMuted(req.Device) {
		return false
	}
	logger.Println("Bot " + req.Device + " Cryosleep muted; dropping knowledge graph")
	kg := pb.KnowledgeGraphResponse{
		Session:     req.Session,
		DeviceId:    req.Device,
		CommandType: NoResult,
		SpokenText:  "",
	}
	_ = req.Stream.Send(&kg)
	return true
}
