package sharelog

import (
	"strings"
	"testing"
)

func testRedactor(speech bool) *redactor {
	return newRedactor(known{
		serials: []string{"00ab12cd", "0dd1beef"}, names: []string{"Sparky", "Vector", "open garage"},
		secrets: []string{"weatherkey123"}, places: []string{"Galway, Ireland"},
		hosts: []string{"llm.myhouse.net", "api.openai.com"}, computers: []string{"JOHNS-PC"},
	}, speech)
}

// The made-up robot log has a Wi-Fi name in plain text, in quotes and as hex.
const robotText = `wpa_supplicant 635 wlan0: Trying to associate with SSID 'O'Brien Home 5G'
vic-switchboard - Service path: /net/connman/service/wifi_02005e100001_4f27427269656e20486f6d65203547_managed_psk
connected to O'Brien Home 5G now, hex 4f27427269656e20486f6d65203547
CTRL-EVENT-DISCONNECTED bssid=02:00:5e:10:00:02 reason=0
Hostname: Vector-Z9Z9
ssid = Cafe Upstairs
from 192.168.1.20:443 to 192.168.1.7, again 192.168.1.20, out 81.2.3.4, fe80::1234:5678
{"Passphrase":"hunter two","psk":"abc"} password=letmein
`

func TestHidesPrivate(t *testing.T) {
	r := testRedactor(false)
	pod := `2027.01.02 10:00:00: Bot 00ab12cd Transcribed text: my name is john
2027.01.02 10:00:01: LLM response for 00ab12cd: Hi John
your doctor called
2027.01.02 10:00:02: Bot 00ab12cd Perfect match for intent intent_clock_time (what time is it)
2027.01.02 10:00:02: Intent matched: intent_clock_time, transcribed text: 'what's john's time', device: 00ab12cd
2027.01.02 10:00:03: Lat: 53.27, Lon: -9.05
2027.01.02 10:00:03: Name: Galway
2027.01.02 10:00:03: Bot 00AB12CD Executing: /bin/sh garage.sh john
2027.01.02 10:00:04: open garage
2027.01.02 10:00:05: GET https://api.weatherapi.com/v1/current.json?key=weatherkey123&q=Galway
2027.01.02 10:00:05: Post "https://user:pw@llm.myhouse.net:8443/v1": dial tcp: lookup llm.myhouse.net: no such host
2027.01.02 10:00:06: LLM error: Incorrect API key provided: sk-proj-abcd****wxyz, mail john@example.com
2027.01.02 10:00:06: Authorization: Bearer abcdefghijklmnop eyJhbGci.eyJzdWIi.c2ln tok 0123456789abcdefABCDEF==
2027.01.02 10:00:07: open C:\Users\john\wire-pod\x and /home/john/wire-pod on JOHNS-PC
2027.01.02 10:00:07: 0dd1beef called Sparky at {"default_location":"Dublin 8"}
`
	r.learn(robotText)
	r.learn(pod)
	got := r.cleanPod(pod) + r.clean(robotText)
	low := strings.ToLower(got)
	for _, bad := range []string{"john", "doctor", "galway", "53.27", "-9.05", "garage", "weatherkey", "myhouse", "user:pw", "sk-proj",
		"example.com", "abcdefghijklmnop", "eyj", "0123456789abcdef", "0dd1beef", "00ab12cd", "sparky", "dublin", "what time",
		"o'brien", "4f2742", "02005e100001", "02:00:5e", "z9z9", "cafe", "upstairs", "192.168", "81.2.3", "fe80", "hunter", "letmein", `"abc"`} {
		if strings.Contains(low, bad) {
			t.Errorf("%q is still there", bad)
		}
	}
	for _, want := range []string{"intent_clock_time", "api.weatherapi.com/v1/current.json", "no such host", "reason=0", ":443", "10:00:07"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is gone", want)
		}
	}
	if t.Failed() {
		t.Log(got)
	}
}

func TestSameLabel(t *testing.T) {
	r := testRedactor(false)
	r.learn(robotText)
	got := r.clean(robotText)
	if strings.Count(got, "[WIFI-1]") != 4 {
		t.Errorf("the Wi-Fi name should have one label in all 4 places:\n%s", got)
	}
	if !strings.Contains(got, "from [IP-1]:443 to [IP-2], again [IP-1], out [PUBLIC-IP-1], [IP-3]") {
		t.Errorf("addresses:\n%s", got)
	}
	if a, b := r.clean("00ab12cd"), r.clean("00AB12CD"); a != b {
		t.Errorf("one serial, two labels: %s %s", a, b)
	}
}

func TestKeepsSpeechWhenAsked(t *testing.T) {
	got := testRedactor(true).cleanPod("2027.01.02 10:00:00: Bot 00ab12cd Transcribed text: what time is it\n")
	if !strings.Contains(got, "what time is it") || strings.Contains(got, "00ab12cd") {
		t.Error(got)
	}
}

// What is needed to find a problem has to stay as it is.
func TestKeepsUseful(t *testing.T) {
	r := testRedactor(false)
	for _, s := range []string{
		"01-01 19:49:26.257 info logwrapper 970 Error creating Chipper: rpc error: code = DeadlineExceeded desc = received context error while waiting for new LB policy update: context deadline exceeded",
		"01-01 19:49:26.257 info vic-engine 964 @robot.cloud_response_failed Timeout    1    1084265",
		"vic-anim 918 @mic_data_system.speech_trigger_recognized HEY_VECTOR  0.000000  9 12 2025 3085 1071939",
		"WallyOS 3.0.2.142 and 3.0.2.142d on escapepod.local:443, 127.0.0.1",
		"Vector-size eyes, Vector found, token refresh: waiting for 611h13m51.5s",
		"Token: Incoming Refresh Token request",
		"#03 pc 0001f2a4 /anki/lib/libcozmo_engine.so (_ZN4Anki6Vector15BehaviorManager6UpdateERNS0_12BehaviorInfoE+120)",
		"std::__1::basic_string face::add Foo::Bar 10:22:33",
		"Commit SHA: bbb9a55",
		"systemd 1 getty@tty1.service: Deactivated successfully.",
	} {
		if got := r.clean(s); got != s {
			t.Errorf("changed:\n%s\n%s", s, got)
		}
	}
}
