// Package gohand exposes only Manager's embedded, host-controlled runtime.
package gohand

import "github.com/SARTHAK2511/GoHand/internal/loop"

const BoardDescription = loop.BoardDescription

type Host = loop.Host
type Invocation = loop.Invocation
type Meter = loop.Meter
type ContextBudget = loop.ContextBudget
type Snapshot = loop.Snapshot

type ReplayMessage = loop.ReplayMessage

func ReplaySnapshot(protocol string, working, original []ReplayMessage) Snapshot {
	return loop.ReplaySnapshot(protocol, working, original)
}
