package bootserver

import (
	"sync"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/enrol"
)

// ticketBook makes a network start's ticket good for one machine. It forgets when the server restarts, and so do
// the tickets after half an hour.
type ticketBook struct {
	mu   sync.Mutex
	used map[string]ticketUse
}

type ticketUse struct {
	host string
	at   time.Time
}

// use records the machine that shows a ticket and tells whether it is the first one to do so.
func (b *ticketBook) use(nonce, host string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for n, u := range b.used {
		if now.Sub(u.at) > enrol.TicketLifetime {
			delete(b.used, n)
		}
	}
	if u, ok := b.used[nonce]; ok {
		return u.host == host
	}
	if b.used == nil {
		b.used = map[string]ticketUse{}
	}
	b.used[nonce] = ticketUse{host: host, at: now}
	return true
}
