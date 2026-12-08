package fakegraph

import "fmt"

const maxGraphPageSize = 50

// The L-GRAPH workload can contain 10,000 messages of up to 60 KiB each.
const maxFixtureEntries = 100_000
const maxFixtureBytes = 1 << 30

func (s *Server) reserveFixtureLocked(bytes int) error {
	if s.fixtureEntries >= maxFixtureEntries || bytes > maxFixtureBytes-s.fixtureBytes {
		return fmt.Errorf("fakegraph: fixture limit reached")
	}
	s.fixtureEntries++
	s.fixtureBytes += bytes
	return nil
}
