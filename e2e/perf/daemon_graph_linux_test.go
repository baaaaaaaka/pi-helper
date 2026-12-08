package perf

import (
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
)

func logGraphRate(t *testing.T, requests []fakegraph.Request, from, until time.Time) (workReads, workMembers int) {
	t.Helper()
	routes := make(map[string]int)
	var graph int
	for _, req := range requests {
		if req.Host != "graph.microsoft.com" || req.At.Before(from) || !req.At.Before(until) {
			continue
		}
		graph++
		routes[req.Route]++
		if req.ChatID != perfControl {
			switch req.Route {
			case "GET /chats/{chat}/messages":
				workReads++
			case "GET /chats/{chat}/members":
				workMembers++
			}
		}
	}
	minutes := until.Sub(from).Minutes()
	t.Logf("Graph per minute total=%.2f work_reads=%.2f work_members=%.2f; window counts=%v",
		float64(graph)/minutes, float64(workReads)/minutes, float64(workMembers)/minutes, routes)
	return workReads, workMembers
}
