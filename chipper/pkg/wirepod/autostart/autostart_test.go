package autostart

import "testing"

func TestGetSet(t *testing.T) {
	oldD, oldS := inDocker, systemctl
	defer func() { inDocker, systemctl, App = oldD, oldS, nil }()
	t.Setenv("INVOCATION_ID", "")

	inDocker = func() bool { return true }
	if i := Get(); i.Kind != "docker" || i.CanSwitch || !i.On {
		t.Fatalf("docker: %+v", i)
	}
	if Set(false) == nil {
		t.Fatal("docker can't be switched")
	}

	inDocker = func() bool { return false }
	if i := Get(); i.Kind != "manual" || i.CanSwitch {
		t.Fatalf("by hand: %+v", i)
	}

	// an app's own switch wins
	on := false
	App = &Hook{Kind: "windows", Get: func() bool { return on }, Set: func(v bool) error { on = v; return nil }}
	if err := Set(true); err != nil || !Get().On || !Get().CanSwitch {
		t.Fatalf("app: %v %+v", err, Get())
	}
	App = &Hook{Kind: "android", Note: "x"}
	if i := Get(); i.CanSwitch || i.Note != "x" || Set(true) == nil {
		t.Fatalf("android: %+v", i)
	}
}
