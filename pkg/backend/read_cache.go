package backend

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
	"weak"
)

// readCache lets the panels of one data source share the lists that they read (ADR-0019).
// A query with the header of the alerting does not use it.
type readCache struct {
	maxAge time.Duration // from the start of a read until a query asks; 0: nothing is shared

	mu     sync.Mutex
	reads  []*sharedRead // oldest first
	closed bool
}

const (
	defaultCacheTime = 30 * time.Second
	maxCacheTime     = 5 * time.Minute
	maxCacheBytes    = 32 << 20 // estimated, per data source
	maxCachedReads   = 200

	// A query uses the running read of another one only if that read is at most this old when
	// the query asks. When the read gets older, the query also reads itself: the other read
	// can hang. The first result counts.
	joinTime = 5 * time.Second

	// A range that ends within this time before now moves on with every refresh.
	liveRange = 2 * time.Minute
	// The browser computes the two ends of a range one after the other.
	rangeSlack = time.Second
)

// rowList is the result of a read. Queries share the rows: they must not change them.
type rowList struct {
	rows    []map[string]any
	cut     bool      // there may be more rows than the query asked for
	notices []string  // what is missing. Such a list is not shared
	started time.Time // of the first request; zero: when the read started
}

// readKey identifies a list. from and to are the time range, if the list depends on it.
type readKey struct {
	params   string // API and everything else of the request
	from, to time.Time
}

type sharedRead struct {
	key     readKey
	started time.Time
	cancel  context.CancelFunc
	waiting int           // queries; the read stops if none is left
	done    chan struct{} // closed when the fields below are set
	list    rowList
	err     error
	memory  int
	expiry  *time.Timer
}

func (r *sharedRead) isDone() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *sharedRead) complete() bool { return r.err == nil && len(r.list.notices) == 0 }

// matches reports whether the list of r answers a request for key. A range that ends now has
// other limits a few seconds later. The older list answers it if both limits moved on at most
// with the clock, and by no more than maxAge and a tenth of the range.
func (r *sharedRead) matches(key readKey, now time.Time, maxAge time.Duration) bool {
	if r.key.params != key.params {
		return false
	}
	end, start := key.to.Sub(r.key.to), key.from.Sub(r.key.from)
	if end == 0 && start == 0 {
		return true
	}
	return r.started.Sub(r.key.to) < liveRange && now.Sub(key.to) < liveRange &&
		end >= -rangeSlack && end <= now.Sub(r.started)+rangeSlack &&
		start >= -rangeSlack && start <= max(end, 0)+rangeSlack &&
		max(end.Abs(), start.Abs()) <= min(maxAge, key.to.Sub(key.from)/10)
}

// get returns the list for key: that of another query, or the result of read. A failed,
// incomplete or old list of another query is not used, and it does not end the query.
func (c *readCache) get(ctx context.Context, qm *QueryModel, api string, key readKey, read func(context.Context) (rowList, error)) (rowList, error) {
	if c.maxAge == 0 || qm.fromAlert {
		return read(ctx)
	}
	asked := time.Now()
	use := func(o *sharedRead) rowList {
		if age := asked.Sub(o.list.started); age >= time.Second {
			// The range can end before the read began: then the data is as old as that.
			qm.dataAge = time.Since(o.list.started) + max(0, key.to.Sub(o.key.to)-age)
		}
		return o.list
	}
	var own *sharedRead
	var ownDone, otherDone <-chan struct{}
	var alone <-chan time.Time
	r, isNew := c.join(ctx, key, read)
	defer c.leave(r)
	result := func() (rowList, error) { // of the own read
		// The other read began earlier: at the deadline, it can have a part when this has none.
		if own != r && errors.Is(own.err, context.DeadlineExceeded) && r.isDone() && r.err == nil {
			return use(r), nil
		}
		return use(own), own.err
	}
	if isNew {
		own, ownDone = r, r.done
	} else if otherDone = r.done; !r.isDone() {
		alone = time.After(time.Until(r.started.Add(min(joinTime, c.maxAge))))
	}
	for {
		select {
		case <-ownDone:
			return result()
		case <-otherDone:
			// Its age does not matter any more: it was young enough when this query asked.
			if r.complete() {
				return use(r), nil
			}
			otherDone = nil
		case <-alone:
		case <-ctx.Done():
			if err := ctx.Err(); own == nil || !errors.Is(err, context.DeadlineExceeded) {
				msg := "did not answer in time"
				if errors.Is(err, context.Canceled) {
					msg = "request was cancelled"
				}
				return rowList{}, &apiError{api: api, msg: msg, cause: err, unsent: true}
			}
			// The own read has the same deadline, so it ends now, maybe with a part of the list.
			<-ownDone
			return result()
		}
		if own == nil {
			own = c.start(ctx, key, read)
			defer c.leave(own)
			ownDone = own.done
		}
	}
}

// join returns a read of another query for key, or starts one.
func (c *readCache) join(ctx context.Context, key readKey, read func(context.Context) (rowList, error)) (r *sharedRead, isNew bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for _, o := range slices.Backward(c.reads) {
		// A finished list is better than a running read.
		done := o.isDone()
		usable := done && now.Sub(o.list.started) <= c.maxAge || !done && r == nil && now.Sub(o.started) <= min(joinTime, c.maxAge)
		if usable && o.matches(key, now, c.maxAge) {
			if r = o; done {
				break
			}
		}
	}
	if r != nil {
		r.waiting++
		return r, false
	}
	return c.startLocked(ctx, key, read), true
}

func (c *readCache) start(ctx context.Context, key readKey, read func(context.Context) (rowList, error)) *sharedRead {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startLocked(ctx, key, read)
}

// startLocked starts a read that does not end if the query is cancelled, because others can
// join it. It has the deadline of the query: that decides whether a 429 is waited for.
func (c *readCache) startLocked(ctx context.Context, key readKey, read func(context.Context) (rowList, error)) *sharedRead {
	deadline, _ := ctx.Deadline() // set by dsInstance.query
	ctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	r := &sharedRead{key: key, started: time.Now(), cancel: cancel, waiting: 1, done: make(chan struct{})}
	c.reads = append(c.reads, r)
	go func() {
		defer cancel()
		defer c.finish(r)
		// The SDK's panic handler does not cover this goroutine.
		defer func() {
			if p := recover(); p != nil {
				r.list, r.err = rowList{}, errors.New("internal error in the data source plugin")
			}
		}()
		r.list, r.err = read(ctx)
		if t := r.list.started; t.IsZero() || t.After(r.started) {
			r.list.started = r.started
		}
	}()
	return r
}

// leave is called when a query does not need r any more.
func (c *readCache) leave(r *sharedRead) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.waiting--; r.waiting == 0 && !r.isDone() {
		r.cancel()
		c.remove(r) // a new query must not wait for the cancelled read
	}
}

// finish keeps a complete list until it is too old.
func (c *readCache) finish(r *sharedRead) {
	r.memory = len(r.key.params) + rowsMemory(r.list.rows)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(r.done)
	left := c.maxAge - time.Since(r.list.started)
	if !r.complete() || left <= 0 || c.closed || r.memory > maxCacheBytes || !slices.Contains(c.reads, r) {
		c.remove(r)
		return
	}
	// Weak: the timer must not keep the lists of a data source that is gone.
	weakCache, weakRead := weak.Make(c), weak.Make(r)
	r.expiry = time.AfterFunc(left, func() {
		if c, r := weakCache.Value(), weakRead.Value(); c != nil && r != nil {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.remove(r)
		}
	})
	// The newest lists stay.
	lists, bytes := 0, 0
	for _, o := range slices.Backward(slices.Clone(c.reads)) {
		if o != r && !o.isDone() {
			continue
		}
		if lists, bytes = lists+1, bytes+o.memory; lists > maxCachedReads || bytes > maxCacheBytes {
			c.remove(o)
		}
	}
}

// remove is called with the lock held.
func (c *readCache) remove(r *sharedRead) {
	if r.expiry != nil {
		r.expiry.Stop()
	}
	c.reads = slices.DeleteFunc(c.reads, func(o *sharedRead) bool { return o == r })
}

// close forgets all lists. Running reads end with their queries.
func (c *readCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, r := range slices.Clone(c.reads) {
		if r.isDone() {
			c.remove(r)
		}
	}
}

// rowsMemory estimates the memory of rows, as fieldDecoder does.
func rowsMemory(rows []map[string]any) (n int) {
	for _, row := range rows {
		n += mapMemory(len(row))
		for _, v := range row {
			n += 8
			if s, ok := v.(string); ok {
				n += 16 + len(s)
			}
		}
	}
	return n
}
