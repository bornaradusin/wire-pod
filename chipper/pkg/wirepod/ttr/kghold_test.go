package wirepod_ttr

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

func grantedMsg() *vectorpb.BehaviorControlResponse {
	return &vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlGrantedResponse{ControlGrantedResponse: &vectorpb.ControlGrantedResponse{}}}
}

func lostMsg() *vectorpb.BehaviorControlResponse {
	return &vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlLostEvent{ControlLostEvent: &vectorpb.ControlLostResponse{}}}
}

func inTime(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stuck: " + what)
	}
}

// the connection breaks during the answer: the caller's stop must still be taken
func TestKGControlStopAfterDroppedConnection(t *testing.T) {
	robot, drop := context.WithCancel(context.Background())
	defer drop()
	f := &fakeKGStream{make(chan *vectorpb.BehaviorControlResponse, 2), make(chan *vectorpb.BehaviorControlRequest, 3), robot}
	start, stop := make(chan bool), make(chan bool)
	hold := newKGHold()
	go runKGControl(context.Background(), f, start, stop, time.Millisecond, hold)
	f.events <- grantedMsg()
	<-start
	drop()
	inTime(t, "speaking after the connection broke", func() {
		for {
			if _, ok := hold.wait(time.Second); !ok {
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
	inTime(t, "stop after the connection broke", func() { stop <- true })
}

// a reaction cuts a sentence off: it is said again once control is back, and the next one only once
func TestKGHoldRepeatsCutOffSentence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeKGStream{make(chan *vectorpb.BehaviorControlResponse, 4), make(chan *vectorpb.BehaviorControlRequest, 9), ctx}
	start, stop := make(chan bool), make(chan bool)
	hold := newKGHold()
	go runKGControl(ctx, f, start, stop, time.Millisecond, hold)
	waitSend(t, f.sends)
	f.events <- grantedMsg()
	<-start
	said := 0
	inTime(t, "a sentence that was cut off", func() {
		hold.do(kgHoldTries, func(c context.Context) error {
			said++
			if said == 1 {
				f.events <- lostMsg()
				<-c.Done() // the robot never answers this one
				go func() {
					waitSend(t, f.sends) // control is asked for again
					f.events <- grantedMsg()
				}()
				return c.Err()
			}
			return nil
		})
	})
	if said != 2 {
		t.Fatalf("said %d times, want 2", said)
	}
	hold.do(kgHoldTries, func(context.Context) error { said++; return nil })
	hold.do(kgHoldTries, func(context.Context) error { said++; return errors.New("failed for another reason") })
	if said != 4 {
		t.Fatalf("said %d times, want 4", said)
	}
	stop <- true
}

// touched or woken while he speaks: he stops, and doesn't start the sentence again
func TestKGHoldStopsWhenInterrupted(t *testing.T) {
	hold := newKGHold()
	hold.granted()
	said := 0
	inTime(t, "an interrupted sentence", func() {
		hold.do(kgHoldTries, func(c context.Context) error {
			said++
			hold.end()
			<-c.Done()
			return c.Err()
		})
		hold.do(kgHoldTries, func(context.Context) error { said++; return nil })
	})
	if said != 1 {
		t.Fatalf("said %d times, want 1", said)
	}
	var none *kgHold
	none.do(kgHoldTries, func(context.Context) error { said++; return nil })
	if said != 2 {
		t.Fatal("without an AI answer running, it should be said once")
	}
}
