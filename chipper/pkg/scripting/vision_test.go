package scripting

import (
	"context"
	"errors"
	"testing"
)

func TestDescribeCameraFor(t *testing.T) {
	old := DescribePhoto
	t.Cleanup(func() { DescribePhoto = old })
	photo := func(context.Context) ([]byte, error) { return []byte{0xff, 0xd8}, nil }

	DescribePhoto = nil
	if _, err := describeCameraFor(context.Background(), photo, ""); err == nil {
		t.Error("no hook: no error")
	}
	var gotQ string
	DescribePhoto = func(_ context.Context, jpeg []byte, q string) (string, error) {
		gotQ = q
		return "A cat.", nil
	}
	if a, err := describeCameraFor(context.Background(), photo, "who is this?"); err != nil || a != "A cat." || gotQ != "who is this?" {
		t.Errorf("got %q %v %q", a, err, gotQ)
	}
	if _, err := describeCameraFor(context.Background(), func(context.Context) ([]byte, error) { return nil, errors.New("offline") }, ""); err == nil {
		t.Error("capture error: no error")
	}
	if _, err := describeCameraFor(context.Background(), func(context.Context) ([]byte, error) { return nil, nil }, ""); err == nil {
		t.Error("empty photo: no error")
	}
	// a script that calls it still validates
	if err := ValidateLuaScript(`local a, e = describeCamera("what is it?") if a ~= "" then sayText(a) end`); err != nil {
		t.Errorf("validate: %v", err)
	}
}
