package server

import "sync"

// streams counts the calls that last (watches, followed logs, sessions) of each person. The server's own limits
// leave them out, so without this one person could take every connection and all the memory.
type streams struct {
	max int

	mu   sync.Mutex
	open map[string]int
}

// acquire takes a place for the user. release gives it back; ok is false when the user has too many.
func (s *streams) acquire(user string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[user] >= s.max {
		return nil, false
	}
	if s.open == nil {
		s.open = map[string]int{}
	}
	s.open[user]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.open[user]--; s.open[user] <= 0 {
			delete(s.open, user)
		}
	}, true
}
