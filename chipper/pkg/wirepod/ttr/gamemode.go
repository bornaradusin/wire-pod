package wirepod_ttr

import (
	"strings"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

// IsGameMode reports whether the robot streamed this request in game mode: an answer to a
// question it asked itself (yes/no, blackjack), not a voice command. Such answers are only
// matched against the stock intents; anything else gets the normal no-match intent.
func IsGameMode(req interface{}) bool {
	switch r := req.(type) {
	case *vtt.IntentRequest:
		return r != nil && r.FirstReq.GetMode() == pb.RobotMode_GAME
	case *vtt.IntentGraphRequest:
		return r != nil && r.FirstReq.GetMode() == pb.RobotMode_GAME
	}
	return false
}

var answerPunctuation = strings.NewReplacer(
	"’", "'", ",", " ", ".", " ", "!", " ", "?", " ", "¿", " ", "¡", " ",
	"，", " ", "。", " ", "！", " ", "？", " ", "、", " ",
)

// normalizeAnswer drops the punctuation speech-to-text puts in a short answer ("No, thanks."),
// so that it matches "no thanks".
func normalizeAnswer(s string) string {
	return strings.Join(strings.Fields(answerPunctuation.Replace(s)), " ")
}
