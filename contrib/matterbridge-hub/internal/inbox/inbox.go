// Package inbox keeps the most recent messages of the matterbridge stream in a
// bounded in-memory ring, so agents can read them without draining the
// bridge's own /api/messages buffer.
package inbox

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/matterbridge-org/matterbridge/contrib/matterbridge-hub/internal/mbapi"
)

// Reconnect backoff of Follow: doubles from minBackoff up to maxBackoff and
// starts over after a connection that delivered the greeting.
const (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
)

// Inbox is a fixed-capacity ring of messages; the oldest is overwritten first.
type Inbox struct {
	mu    sync.Mutex
	ring  []mbapi.Message
	next  int
	count int
}

// New returns an inbox holding at most capacity messages. capacity must be
// positive.
func New(capacity int) *Inbox {
	if capacity <= 0 {
		panic("inbox: capacity must be positive")
	}

	return &Inbox{ring: make([]mbapi.Message, capacity)}
}

// Add stores msg, evicting the oldest message when the inbox is full.
func (i *Inbox) Add(msg mbapi.Message) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.ring[i.next] = msg
	i.next = (i.next + 1) % len(i.ring)

	if i.count < len(i.ring) {
		i.count++
	}
}

// Recent returns up to limit of the newest messages, oldest first. A
// non-empty gateway keeps only the messages of that gateway.
func (i *Inbox) Recent(gateway string, limit int) []mbapi.Message {
	i.mu.Lock()
	defer i.mu.Unlock()

	picked := make([]mbapi.Message, 0, min(limit, i.count))

	for n := 1; n <= i.count && len(picked) < limit; n++ {
		msg := i.ring[(i.next-n+len(i.ring))%len(i.ring)]
		if gateway == "" || msg.Gateway == gateway {
			picked = append(picked, msg)
		}
	}

	for l, r := 0, len(picked)-1; l < r; l, r = l+1, r-1 {
		picked[l], picked[r] = picked[r], picked[l]
	}

	return picked
}

// Follow consumes the bridge stream into the inbox until ctx is done. The
// greeting is not stored. When the stream ends or fails, Follow logs it and
// reconnects with backoff: the bridge restarts independently of this process.
func (i *Inbox) Follow(ctx context.Context, client *mbapi.Client, logger *log.Logger) {
	backoff := minBackoff

	for ctx.Err() == nil {
		greeted := false

		err := client.Stream(ctx, func(msg mbapi.Message) {
			if msg.Event == mbapi.EventAPIConnected {
				greeted = true

				return
			}

			i.Add(msg)
		})
		if ctx.Err() != nil {
			return
		}

		if greeted {
			backoff = minBackoff
		}

		logger.Printf("stream ended (%v), reconnecting in %s", err, backoff)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}

		backoff = min(2*backoff, maxBackoff)
	}
}
