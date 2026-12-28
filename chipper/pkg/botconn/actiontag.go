package botconn

import (
	"sync"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

const (
	FirstActionTag = int32(vectorpb.ActionTagConstants_FIRST_SDK_TAG)
	LastActionTag  = int32(vectorpb.ActionTagConstants_LAST_SDK_TAG)
)

var (
	tagMu  sync.Mutex
	tagSeq = FirstActionTag - 1
)

// NextActionTag numbers a robot action: robots refuse one without a tag in this range.
func NextActionTag() int32 {
	tagMu.Lock()
	defer tagMu.Unlock()
	if tagSeq < FirstActionTag || tagSeq >= LastActionTag {
		tagSeq = FirstActionTag
	} else {
		tagSeq++
	}
	return tagSeq
}

// SetNextActionTag makes tag the next one (tests).
func SetNextActionTag(tag int32) {
	tagMu.Lock()
	tagSeq = tag - 1
	tagMu.Unlock()
}
