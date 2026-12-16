package gateway

import (
	"container/list"
	"context"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/usage"
)

const capacityPoll = 75 * time.Millisecond

// routeQueues bounds parked requests. Only the head of each local route queue
// polls for a shared credential slot.
type routeQueues struct {
	mu   sync.Mutex
	byID map[uuid.UUID]*list.List
}

func (q *routeQueues) join(id uuid.UUID, limit int) (<-chan struct{}, func()) {
	q.mu.Lock()
	if q.byID == nil {
		q.byID = make(map[uuid.UUID]*list.List)
	}
	queue := q.byID[id]
	if queue == nil {
		queue = list.New()
		q.byID[id] = queue
	}
	if queue.Len() >= limit {
		q.mu.Unlock()
		return nil, nil
	}
	ready := make(chan struct{})
	item := queue.PushBack(ready)
	if queue.Front() == item {
		close(ready)
	}
	q.mu.Unlock()
	return ready, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		wasFirst := queue.Front() == item
		queue.Remove(item)
		if queue.Len() == 0 {
			delete(q.byID, id)
		} else if wasFirst {
			close(queue.Front().Value.(chan struct{}))
		}
	}
}

// QueueDepth reports the number of requests parked for the route on this instance.
func (g *Gateway) QueueDepth(id uuid.UUID) int {
	g.queues.mu.Lock()
	defer g.queues.mu.Unlock()
	if queue := g.queues.byID[id]; queue != nil {
		return queue.Len()
	}
	return 0
}

type capacityWait struct {
	leave        func()
	since, until time.Time
}

func (q *capacityWait) close() {
	if q.leave != nil {
		q.leave()
		q.leave = nil
	}
}

// poll waits its turn once, then paces attempts to claim a slot.
func (q *capacityWait) poll(ctx context.Context, x *exchange) bool {
	if q.leave == nil {
		ready, leave := x.g.queues.join(x.route.ID, x.route.QueueLimit)
		if leave == nil {
			x.queueError = "route_queue_full"
			return false
		}
		q.leave, q.since = leave, time.Now()
		q.until = q.since.Add(time.Duration(x.route.QueueWaitMillis) * time.Millisecond)
		wait, cancel := context.WithDeadline(ctx, q.until)
		defer cancel()
		select {
		case <-ready:
		case <-wait.Done():
			x.queueError = "route_queue_timeout"
			return false
		}
	}
	wait, cancel := context.WithDeadline(ctx, q.until)
	defer cancel()
	timer := time.NewTimer(min(capacityPoll, max(5*time.Millisecond, time.Until(q.until)/2)))
	defer timer.Stop()
	select {
	case <-timer.C:
		if wait.Err() == nil {
			return true
		}
	case <-wait.Done():
	}
	x.queueError = "route_queue_timeout"
	return false
}

func (q *capacityWait) expired() bool {
	return !q.until.IsZero() && !time.Now().Before(q.until)
}

func (q *capacityWait) admitted(x *exchange, c inference.Candidate) {
	if q.leave == nil {
		return
	}
	q.close()
	rec := x.call.Record
	rec.RoutingEvents = append(rec.RoutingEvents, usage.RoutingEvent{Action: "wait", Reason: "route_queue",
		Provider: c.Up.Name, Credential: c.Label(), Model: c.Target.Model, WaitMillis: int(time.Since(q.since).Milliseconds())})
}
