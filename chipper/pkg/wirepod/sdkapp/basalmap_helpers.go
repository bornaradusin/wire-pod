package sdkapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	basalEnginePort     = 8888
	basalConsoleTimeout = 5 * time.Second
	basalMaxBodyBytes   = 65536
)

var (
	errBasalNoRobot       = errors.New("robot_not_found")
	errBasalConsoleFailed = errors.New("robot_console_failed")
	errBasalBadAnswer     = errors.New("robot_answer_not_understood")
)

type basalConsoleGetter func(ctx context.Context, ip string, port int, pathQuery string) (int, string, error)

func basalNormalizeESN(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "vic:")
	if !vars.ValidESN(s) {
		return ""
	}
	return s
}

func basalRobotIP(esn string) (string, error) {
	for _, bot := range vars.GetBotInfo().Robots {
		if esn != "" && strings.EqualFold(bot.Esn, esn) {
			ip := net.ParseIP(vars.HostOnly(bot.IPAddress))
			if ip != nil && !ip.IsUnspecified() && !ip.IsMulticast() {
				return ip.String(), nil
			}
			break
		}
	}
	return "", errBasalNoRobot
}

var basalConsoleClient = &http.Client{
	Timeout: basalConsoleTimeout,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: basalConsoleTimeout}).DialContext,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func basalHttpConsoleGet(ctx context.Context, ip string, port int, pathQuery string) (int, string, error) {
	hostPort := net.JoinHostPort(ip, strconv.Itoa(port))
	url := fmt.Sprintf("http://%s%s", hostPort, pathQuery)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := basalConsoleClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, basalMaxBodyBytes+1))
	if err != nil {
		return resp.StatusCode, "", err
	}
	if len(body) > basalMaxBodyBytes {
		return resp.StatusCode, "", errBasalBadAnswer
	}
	return resp.StatusCode, string(body), nil
}

func basalParseConsoleBool(raw string) (bool, error) {
	cleaned := strings.ReplaceAll(raw, "<br>", " ")
	fields := strings.Fields(strings.ToLower(cleaned))
	if len(fields) != 1 {
		return false, errBasalBadAnswer
	}
	switch fields[0] {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errBasalBadAnswer
	}
}

func basalWriteJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
