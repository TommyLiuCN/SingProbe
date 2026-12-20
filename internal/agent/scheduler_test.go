package agent

import (
	"context"
	"fmt"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

func TestSchedulerHonorsIntervalAndDisablesTargets(t *testing.T) {
	m := fakeMeter(t)
	synctest.Test(t, func(t *testing.T) {
		job := task("dns")
		job.IntervalSec = 20
		plan := model.Plan{NodeID: 1, ServerTime: time.Now().Unix() + 60, Targets: []model.Target{job}}
		sched := newScheduler(m)
		defer sched.stop()
		if err := sched.update(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
		first := <-sched.results
		if first.Status != "ok" || first.At != plan.ServerTime || first.JitterMS != nil {
			t.Fatalf("initial sample: %+v", first)
		}
		time.Sleep(15 * time.Second)
		plan.ServerTime += 15
		plan.Targets[0].Name = "renamed"
		if err := sched.update(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
		second := <-sched.results
		if second.At-first.At != 20 || second.JitterMS == nil {
			t.Fatalf("20s interval moved by heartbeat: %+v", second)
		}
		plan.Targets[0].Enabled = false
		if err := sched.update(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if len(sched.results) > 0 || len(sched.jobs) > 0 {
			t.Fatal("disabled target still being measured")
		}
	})
}

func TestSchedulerCancelsInFlightAndLimitsWorkers(t *testing.T) {
	m := fakeMeter(t)
	synctest.Test(t, func(t *testing.T) {
		var started, stopped atomic.Int32
		m.resolve = func(ctx context.Context, _ string, _ int) ([]netip.Addr, error) {
			started.Add(1)
			<-ctx.Done()
			stopped.Add(1)
			return nil, ctx.Err()
		}
		p := model.Plan{NodeID: 1, ServerTime: time.Now().Unix()}
		for i := range maxTasks {
			job := task("https")
			job.ID = int64(i + 1)
			job.Path = fmt.Sprintf("/%d", i)
			p.Targets = append(p.Targets, job)
		}
		sched := newScheduler(m)
		defer sched.stop()
		if err := sched.update(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(sched.jobs) != maxTasks || started.Load() != maxWorkers {
			t.Fatalf("%d jobs ran, expected %d", started.Load(), maxWorkers)
		}
		p.Targets[0].Authorized = false
		if err := sched.update(t.Context(), p); err == nil {
			t.Fatal("invalid plan was accepted")
		}
		if len(sched.results) > 0 || len(sched.jobs) > 0 || started.Load() != stopped.Load() {
			t.Fatalf("jobs not cancelled cleanly: %d started, %d stopped, %d samples", started.Load(), stopped.Load(), len(sched.results))
		}
	})
}

func TestPlanBoundsAndPacing(t *testing.T) {
	first := task("throughput")
	second := first
	second.ID, second.Path = 2, "/2"
	third := second
	third.ID, third.Path = 3, "/3"
	for _, p := range []model.Plan{
		{},
		{NodeID: 1, Targets: make([]model.Target, maxTasks+1)},
		{NodeID: 1, Targets: []model.Target{first, first}},
		{NodeID: 1, Targets: []model.Target{first, second, third}},
	} {
		if validatePlan(p) == nil {
			t.Fatal("accepted oversized or invalid plan")
		}
	}
	sched := newScheduler(nil)
	job := task("trace")
	now := time.Now()
	if wait := sched.pace(job, now); wait != 0 {
		t.Fatalf("new service throttled: %v", wait)
	}
	job.ID++
	if wait := sched.pace(job, now.Add(time.Minute)); wait != 4*time.Minute {
		t.Fatalf("new ID bypassed trace limit: %v", wait)
	}
	if wait := sched.pace(job, now.Add(5*time.Minute)); wait != 0 {
		t.Fatalf("service remains throttled: %v", wait)
	}
}

func TestNoNetworkWhenNoLocalAuthorization(t *testing.T) {
	m := fakeMeter(t)
	m.allow = nil
	m.resolve = func(context.Context, string, int) ([]netip.Addr, error) {
		t.Error("an unapproved target was resolved")
		return nil, nil
	}
	sched := newScheduler(m)
	defer sched.stop()
	if err := sched.update(t.Context(), model.Plan{NodeID: 1, ServerTime: time.Now().Unix(), Targets: []model.Target{task("icmp")}}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-sched.results:
		if r.Status != "missing" || r.Reason != "not_allowed" || r.LossPct != nil {
			t.Fatalf("unclear denial reason: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing not_allowed sample")
	}
}
