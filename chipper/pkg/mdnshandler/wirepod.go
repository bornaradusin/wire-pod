package mdnshandler

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/zeroconf"
)

// AdvertiseWirePod announces this wire-pod's web server as a _wirepod._tcp service, so apps such as
// Home Assistant can find it. Separate from the escapepod.local announcement, which robots use.
// The announcement is renewed when the address changes.
func AdvertiseWirePod(id, version string) {
	if os.Getenv("DISABLE_MDNS") == "true" {
		return
	}
	port, err := strconv.Atoi(vars.WebPort)
	if err != nil {
		return
	}
	short := strings.ReplaceAll(id, "-", "")
	if len(short) > 6 {
		short = short[:6]
	}
	host := "wire-pod-" + short
	txt := []string{"id=" + id, "version=" + version, "api=1"}
	var server *zeroconf.Server
	lastIP := ""
	for {
		ip := vars.GetOutboundIP().String()
		if ip != lastIP || server == nil {
			if server != nil {
				server.Shutdown()
				server = nil
			}
			server, err = zeroconf.RegisterProxy("wire-pod "+short, "_wirepod._tcp", "local.", port, host, []string{ip}, txt, nil)
			if err != nil {
				logger.Println("mDNS: couldn't announce wire-pod: ", err)
			} else {
				logger.Println("mDNS: announcing wire-pod as _wirepod._tcp on " + ip + ":" + vars.WebPort)
				lastIP = ip
			}
		}
		time.Sleep(time.Minute)
	}
}
