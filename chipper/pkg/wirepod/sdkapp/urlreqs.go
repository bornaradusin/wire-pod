package sdkapp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
)

var transCfg = &http.Transport{
	TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
}

var sdkSettingsClient = &http.Client{
	Transport: transCfg,
	Timeout:   10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func updateSettings(robot *Robot, settings map[string]interface{}) error {
	return updateSettingsWithClient(sdkSettingsClient, "https://"+robot.Target, robot.GUID, settings)
}

// SetRobotVolume sets a robot's own volume (0-5). It goes over HTTP, by name: WireOS robots number their settings
// differently from the SDK (custom_eye_color moved the later ones up), so its UpdateSettings call is answered with
// "accepted" and does nothing.
func SetRobotVolume(ctx context.Context, esn string, volume int32) error {
	info, err := botconn.Lookup(esn)
	if err != nil {
		return err
	}
	return postSettings(ctx, sdkSettingsClient, "https://"+info.Target, info.GUID, map[string]interface{}{"master_volume": volume})
}

func updateSettingsWithClient(client *http.Client, baseURL, token string, settings map[string]interface{}) error {
	return postSettings(context.Background(), client, baseURL, token, settings)
}

func postSettings(ctx context.Context, client *http.Client, baseURL, token string, settings map[string]interface{}) error {
	body, err := json.Marshal(map[string]interface{}{
		"update_settings": true,
		"settings":        settings,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/update_settings", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("robot settings returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func setCustomEyeColor(robot *Robot, hue string, sat string) error {
	h, err := strconv.ParseFloat(hue, 64)
	if err != nil {
		return fmt.Errorf("invalid hue: %w", err)
	}
	s, err := strconv.ParseFloat(sat, 64)
	if err != nil {
		return fmt.Errorf("invalid saturation: %w", err)
	}
	return updateSettings(robot, map[string]interface{}{
		"custom_eye_color": map[string]interface{}{
			"enabled":    true,
			"hue":        h,
			"saturation": s,
		},
	})
}

func setPresetEyeColor(robot *Robot, value string) error {
	color, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("invalid eye color: %w", err)
	}
	return updateSettings(robot, map[string]interface{}{
		"custom_eye_color": map[string]interface{}{"enabled": false},
		"eye_color":        color,
	})
}

func setSettingSDKstring(robot *Robot, setting string, value string) error {
	return updateSettings(robot, map[string]interface{}{setting: value})
}

func setSettingSDKintbool(robot *Robot, setting string, value string) error {
	if i, err := strconv.Atoi(value); err == nil {
		return updateSettings(robot, map[string]interface{}{setting: i})
	}
	if b, err := strconv.ParseBool(value); err == nil {
		return updateSettings(robot, map[string]interface{}{setting: b})
	}
	return fmt.Errorf("invalid value for %s: %q", setting, value)
}
