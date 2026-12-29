package jdocsserver

import (
	"context"
	"testing"

	"github.com/digital-dream-labs/api/go/jdocspb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// The list of keys a robot accepts (vic.AppTokens) can't be written over the network: anyone on the network
// could otherwise add a key of their own, and the robot fetches the list from wire-pod.
func TestAppTokensCantBeWritten(t *testing.T) {
	dir := t.TempDir()
	vars.JdocsDir, vars.JdocsPath, vars.BotInfoPath = dir, dir+"/jdocs.json", dir+"/botSdkInfo.json"
	s := NewJdocsServer()
	_, err := s.WriteDoc(context.Background(), &jdocspb.WriteDocReq{
		Thing: "vic:00e20145", DocName: "vic.AppTokens",
		Doc: &jdocspb.Jdoc{DocVersion: 1, FmtVersion: 1, JsonDoc: `{"client_tokens":[{"hash":"attacker"}]}`},
	})
	if err == nil {
		t.Fatal("ATTACK SUCCEEDED: vic.AppTokens was written over the network")
	}
	if _, exists := vars.GetJdoc("vic:00e20145", "vic.AppTokens"); exists {
		t.Fatal("ATTACK SUCCEEDED: the written vic.AppTokens was stored")
	}
	// other documents, such as the robot's settings, are still written as before
	if _, err := s.WriteDoc(context.Background(), &jdocspb.WriteDocReq{
		Thing: "vic:00e20145", DocName: "vic.RobotSettings",
		Doc:   &jdocspb.Jdoc{DocVersion: 1, FmtVersion: 1, JsonDoc: `{}`},
	}); err != nil {
		t.Fatalf("robot settings could not be written: %v", err)
	}
}
