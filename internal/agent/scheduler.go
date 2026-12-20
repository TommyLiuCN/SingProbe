package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/singprobe/singprobe/internal/model"
	"github.com/singprobe/singprobe/internal/policy"
)

const (
	maxTasks   = 32
	maxWorkers = 4
	batchSize  = 96
)

type job struct {
	target model.Target
	cancel context.CancelFunc
}

// One timer per active target avoids rounding e.g. a 20 s interval up to two
// heartbeats. No more than maxWorkers measurements may use sockets at once.
type scheduler struct {
	meter   *meter
	jobs    map[int64]job
	wg      sync.WaitGroup
	slots   chan struct{}
	results chan model.Result

	mu     sync.Mutex
	next   map[serviceKey]time.Time
	offset atomic.Int64
}

func newScheduler(m *meter) *scheduler {
	return &scheduler{
		meter: m, jobs: make(map[int64]job), slots: make(chan struct{}, maxWorkers),
		results: make(chan model.Result, batchSize), next: make(map[serviceKey]time.Time),
	}
}

func validatePlan(p model.Plan) error {
	invalid := errors.New("控制端任务列表无效")
	if p.NodeID <= 0 || len(p.Targets) > maxTasks {
		return invalid
	}
	ids := map[int64]bool{}
	downloads := 0
	for _, t := range p.Targets {
		if t.ID <= 0 || ids[t.ID] || policy.ValidateTarget(t) != nil {
			return invalid
		}
		if t.Enabled && t.Kind == "throughput" {
			downloads++
			if downloads > 2 {
				return invalid
			}
		}
		ids[t.ID] = true
	}
	return nil
}

func (s *scheduler) update(ctx context.Context, p model.Plan) error {
	if err := validatePlan(p); err != nil {
		s.stop()
		return err
	}
	// Sample times use controller seconds to avoid losing a newly assigned
	// long-period result when the probe clock is slightly behind. All pacing
	// and traffic budgets stay on the local clock, outside controller influence.
	s.offset.Store(p.ServerTime - time.Now().Unix())
	desired := make(map[int64]model.Target)
	for _, t := range p.Targets {
		if t.Enabled {
			desired[t.ID] = t
		}
	}
	for id, j := range s.jobs {
		t, ok := desired[id]
		if !ok || service(t) != service(j.target) || t.IntervalSec != j.target.IntervalSec || t.MaxBytes != j.target.MaxBytes {
			j.cancel()
			delete(s.jobs, id)
		}
	}
	for id, t := range desired {
		if _, ok := s.jobs[id]; ok {
			continue
		}
		child, cancel := context.WithCancel(ctx)
		s.jobs[id] = job{t, cancel}
		s.wg.Go(func() { s.run(child, t) })
	}
	return nil
}

func (s *scheduler) stop() {
	for _, j := range s.jobs {
		j.cancel()
	}
	clear(s.jobs)
	s.wg.Wait()
}

func (s *scheduler) run(ctx context.Context, t model.Target) {
	var prev model.Result
	for {
		select {
		case <-ctx.Done():
			return
		case s.slots <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-s.slots
			return
		}
		start := time.Now()
		wait := s.pace(t, start)
		if wait == 0 {
			offset := s.offset.Load()
			r, retry := s.meter.measure(ctx, t, start)
			<-s.slots
			if ctx.Err() != nil {
				return
			}
			r.At += offset
			if retry > 0 {
				// Already sampled within this interval (including a restart).
				wait = retry
			} else {
				if t.Kind != "icmp" {
					addJitter(prev, &r, t.IntervalSec)
				}
				prev = r
				select {
				case <-ctx.Done():
					return
				case s.results <- r:
				}
				wait = time.Duration(t.IntervalSec) * time.Second
			}
		} else {
			<-s.slots
		}
		timer := time.NewTimer(time.Until(start.Add(wait)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Keep pacing across changes of ID, interrupted heartbeats and plan updates.
// Even a controller replacing all 32 jobs every 15s cannot grow this map
// indefinitely. Download budgets persist separately across full restarts.
func (s *scheduler) pace(t model.Target, now time.Time) time.Duration {
	if t.Kind == "throughput" {
		return 0
	}
	key := service(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if until := s.next[key]; until.After(now) {
		return until.Sub(now)
	}
	if len(s.next) >= 1024 {
		for k, until := range s.next {
			if !until.After(now) {
				delete(s.next, k)
			}
		}
		if len(s.next) >= 1024 {
			return time.Minute
		}
	}
	s.next[key] = now.Add(time.Duration(t.IntervalSec) * time.Second)
	return 0
}
