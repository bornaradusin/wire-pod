package wirepod_ttr

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// localOrHTTPS accepts an address that what he hears and the password can safely be sent to: https, or plain
// http to this same machine.
func localOrHTTPS(address string) bool {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())
}

const needSafeAddress = " needs a full https address, or http only when it runs on this same computer (http://localhost…)"

// CheckTestFeatures says what is missing before a test feature can be switched on.
func CheckTestFeatures(t vars.TestFeatures) error {
	switch {
	case t.Tasks.Enable && !localOrHTTPS(t.Tasks.URL):
		return errors.New("the task service" + needSafeAddress)
	case t.Tasks.Enable && strings.TrimSpace(t.Tasks.Token) == "":
		return errors.New("the task service needs its access token")
	case t.Tasks.Enable && len(t.Tasks.Targets) == 0:
		return errors.New("choose which list each robot uses")
	case t.Guesser.Enable && !localOrHTTPS(t.Guesser.URL):
		return errors.New("the command guesser" + needSafeAddress)
	case t.Guesser.MinConfidence < 0 || t.Guesser.MinConfidence > 1:
		return errors.New("how sure he must be goes from 0 to 1")
	case t.Voice.Enable && !localOrHTTPS(t.Voice.URL):
		return errors.New("the voice service" + needSafeAddress)
	}
	return nil
}
