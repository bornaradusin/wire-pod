package pluginstore

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestIsPublicAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"::1", false},
		{"10.0.0.1", false},
		{"172.16.5.4", false},
		{"192.168.1.10", false},
		{"169.254.169.254", false},
		{"fe80::1", false},
		{"fe80::1%eth0", false},
		{"0.0.0.0", false},
		{"::", false},
		{"224.0.0.251", false},
		{"ff02::1", false},
		{"fd00::1", false},
		{"100.64.0.1", false},
		{"64:ff9b::10.0.0.1", false},
		{"255.255.255.255", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:169.254.169.254", false},
	}
	for _, tc := range cases {
		if got := isPublicAddr(netip.MustParseAddr(tc.addr)); got != tc.want {
			t.Errorf("isPublicAddr(%s) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestSafeClientBlocksNonPublicDial(t *testing.T) {
	client := newSafeHTTPClient(false)
	for _, target := range []string{
		"https://127.0.0.1/",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.1/",
	} {
		resp, err := client.Get(target)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("GET %s: dial was not blocked", target)
		}
		if !errors.Is(err, errBlockedAddr) {
			t.Errorf("GET %s: want errBlockedAddr, got %v", target, err)
		}
	}
}

func TestSafeClientAllowHTTPPermitsLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	data, err := DownloadBounded(srv.URL, 16, true)
	if err != nil {
		t.Fatalf("DownloadBounded via httptest: %v", err)
	}
	if string(data) != "ok" {
		t.Fatalf("got %q, want %q", data, "ok")
	}
}
