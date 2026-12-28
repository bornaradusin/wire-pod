package wirepod_ttr

import (
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
)

// AlarmReply handles English alarm commands from enrolled robots before AI fallback.
func AlarmReply(esn, text string) (string, bool) {
	engine := alarms.Default()
	if engine == nil {
		return "", false
	}
	if lang := vars.Config().STT.Language; lang != "" && !strings.HasPrefix(strings.ToLower(lang), "en") {
		return "", false
	}
	normalized, err := alarms.NormalizeESN(esn)
	if err != nil {
		return "", false
	}
	for _, bot := range vars.GetBotInfo().Robots {
		if strings.EqualFold(bot.Esn, normalized) {
			return engine.HandleVoice(normalized, text)
		}
	}
	return "", false
}
