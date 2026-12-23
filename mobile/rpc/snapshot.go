package rpc

import (
	"reflect"

	"github.com/sheyiyuan/zero-beat/core/session"
)

// publishKind classifies a snapshot against the last one sent to the UI.
// "position" means only the playhead moved, so the queue can stay put.
// "same" and "full" both send the complete player snapshot.
func publishKind(prev session.Snapshot, hasPrev bool, next session.Snapshot) string {
	if !hasPrev {
		return "full"
	}
	if reflect.DeepEqual(prev, next) {
		return "same"
	}
	prev.Player.Position = 0
	prev.Player.Duration = 0
	next.Player.Position = 0
	next.Player.Duration = 0
	if reflect.DeepEqual(prev, next) {
		return "position"
	}
	return "full"
}
