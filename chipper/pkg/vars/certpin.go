package vars

import "strings"

// Certificate pinning for robots. The first time a robot connects, the token server records the
// sha256 of his certificate (GetBotCertFP returns ""). After that it refuses anyone claiming to be
// that robot who presents a different certificate, so a device on the same network can't impersonate
// him and steal a login token. See pkg/servers/token/token.go.

// GetBotCertFP returns the remembered certificate fingerprint for a robot, or "" if none is stored.
func GetBotCertFP(esn string) string {
	botInfoMu.Lock()
	defer botInfoMu.Unlock()
	for _, bot := range botInfo.Robots {
		if strings.EqualFold(bot.Esn, esn) {
			return bot.CertFP
		}
	}
	return ""
}

// SetBotCertFP remembers a robot's certificate fingerprint, writing it to disk. It is a no-op if the
// robot isn't in the store yet or the value is unchanged.
func SetBotCertFP(esn, fp string) error {
	botInfoMu.Lock()
	defer botInfoMu.Unlock()
	for i := range botInfo.Robots {
		if strings.EqualFold(botInfo.Robots[i].Esn, esn) {
			if botInfo.Robots[i].CertFP == fp {
				return nil
			}
			botInfo.Robots[i].CertFP = fp
			return writeBotInfoLocked()
		}
	}
	return nil
}

// BotKnownAtIP reports whether the robot with this serial is on record at the given IP address. It is
// used to accept a new certificate from a robot that has just been reset, but only from his usual
// address.
func BotKnownAtIP(esn, ip string) bool {
	if ip == "" {
		return false
	}
	botInfoMu.Lock()
	defer botInfoMu.Unlock()
	for _, bot := range botInfo.Robots {
		if strings.EqualFold(bot.Esn, esn) && bot.IPAddress == ip {
			return true
		}
	}
	return false
}

// BotSendsSettingsCert reports whether this robot has shown his certificate for his settings before (jdocs).
func BotSendsSettingsCert(esn string) bool {
	botInfoMu.Lock()
	defer botInfoMu.Unlock()
	for _, bot := range botInfo.Robots {
		if strings.EqualFold(bot.Esn, esn) {
			return bot.SettingsCert
		}
	}
	return false
}

// SetBotSendsSettingsCert records that this robot shows his certificate for his settings. It is a no-op if
// the robot isn't in the store or it is already recorded.
func SetBotSendsSettingsCert(esn string) error {
	botInfoMu.Lock()
	defer botInfoMu.Unlock()
	for i := range botInfo.Robots {
		if strings.EqualFold(botInfo.Robots[i].Esn, esn) {
			if botInfo.Robots[i].SettingsCert {
				return nil
			}
			botInfo.Robots[i].SettingsCert = true
			return writeBotInfoLocked()
		}
	}
	return nil
}
