// Package jobs runs TicketPulse's background work (Zendesk polling, daily
// summaries, Customer Success sync, cache refreshes, and later escalation
// checks and CRM sync) on one scheduler, and records each job's status so
// Diagnostics can show what ran, when, and why it failed.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"time"
)

// Job is one piece of recurring background work.
type Job struct {
	// Name is a stable identifier, such as "zendesk-poll". Used in URLs.
	Name string
	// Title and Description are shown on the Diagnostics page.
	Title       string
	Description string
	// Every is how long to wait after a run finishes before the next one.
	Every time.Duration
	// RunAtStart runs the job as soon as the runner starts instead of
	// waiting one interval.
	RunAtStart bool
	// Enabled, if set, is checked before each run; a disabled job is skipped
	// and shown as off. Use it for features an admin can switch off.
	Enabled func() bool
	// Run does the work. A returned error is recorded as a failure.
	Run func(ctx context.Context) error
}

// Status is what Diagnostics shows for one job.
type Status struct {
	Name        string
	Title       string
	Description string
	Every       time.Duration
	Enabled     bool
	Running     bool
	Runs        int
	Failures    int
	LastStart   time.Time
	LastEnd     time.Time
	LastSuccess time.Time
	LastError   string
	LastErrorAt time.Time
	NextRun     time.Time
}

// LastDuration is how long the last finished run took.
func (s *Status) LastDuration() time.Duration {
	if s.LastEnd.IsZero() || s.LastEnd.Before(s.LastStart) {
		return 0
	}
	return s.LastEnd.Sub(s.LastStart)
}

// Healthy reports whether the last finished run succeeded.
func (s *Status) Healthy() bool {
	return s.LastErrorAt.IsZero() || s.LastSuccess.After(s.LastErrorAt)
}

type entry struct {
	job     Job
	status  Status
	trigger chan struct{}
}

// Runner schedules registered jobs. Each job runs in its own goroutine and
// never overlaps with itself.
type Runner struct {
	mu      sync.Mutex
	entries map[string]*entry
	started bool
	now     func() time.Time
}

// NewRunner returns an empty runner.
func NewRunner() *Runner {
	return &Runner{entries: map[string]*entry{}, now: time.Now}
}

// Register adds a job. It must be called before Start; names must be unique.
// The runner keeps its own copy of j.
func (r *Runner) Register(j *Job) {
	if j.Name == "" || j.Run == nil || j.Every <= 0 {
		panic(fmt.Sprintf("jobs: invalid job %q", j.Name))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		panic("jobs: Register after Start")
	}
	if _, dup := r.entries[j.Name]; dup {
		panic("jobs: duplicate job " + j.Name)
	}
	title := j.Title
	if title == "" {
		title = j.Name
	}
	r.entries[j.Name] = &entry{
		job:     *j,
		status:  Status{Name: j.Name, Title: title, Description: j.Description, Every: j.Every, Enabled: true},
		trigger: make(chan struct{}, 1),
	}
}

// Start launches every registered job and returns immediately. Jobs stop when
// ctx is cancelled.
func (r *Runner) Start(ctx context.Context) {
	r.mu.Lock()
	r.started = true
	entries := make([]*entry, 0, len(r.entries))
	for _, e := range r.entries {
		entries = append(entries, e)
	}
	r.mu.Unlock()
	for _, e := range entries {
		go r.loop(ctx, e)
	}
}

func (r *Runner) loop(ctx context.Context, e *entry) {
	wait := e.job.Every
	if e.job.RunAtStart {
		wait = 0
	}
	for {
		r.mu.Lock()
		e.status.NextRun = r.now().Add(wait)
		r.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-e.trigger:
			timer.Stop()
		}
		_ = r.RunOnce(ctx, e.job.Name) // the result is recorded in the job's status
		wait = e.job.Every
	}
}

// RunOnce runs a job now, in the calling goroutine, unless it is already
// running or switched off. It returns the run's error, if any.
func (r *Runner) RunOnce(ctx context.Context, name string) error {
	r.mu.Lock()
	e, ok := r.entries[name]
	if !ok {
		r.mu.Unlock()
		return fmt.Errorf("jobs: no job %q", name)
	}
	if e.status.Running {
		r.mu.Unlock()
		return nil
	}
	enabled := e.job.Enabled == nil || e.job.Enabled()
	e.status.Enabled = enabled
	if !enabled {
		r.mu.Unlock()
		return nil
	}
	e.status.Running = true
	e.status.LastStart = r.now()
	r.mu.Unlock()

	err := safeRun(ctx, &e.job)

	r.mu.Lock()
	defer r.mu.Unlock()
	end := r.now()
	e.status.Running = false
	e.status.LastEnd = end
	e.status.Runs++
	if err != nil {
		e.status.Failures++
		e.status.LastError = err.Error()
		e.status.LastErrorAt = end
		slog.Error("Background job failed", "job", name, "error", err)
	} else {
		e.status.LastSuccess = end
	}
	return err
}

func safeRun(ctx context.Context, j *Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
			slog.Error("Background job panicked", "job", j.Name, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	return j.Run(ctx)
}

// Trigger asks a started job to run as soon as possible, without waiting for
// its interval. It returns false if there is no such job.
func (r *Runner) Trigger(name string) bool {
	r.mu.Lock()
	e, ok := r.entries[name]
	r.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case e.trigger <- struct{}{}:
	default: // a run is already queued
	}
	return true
}

// Statuses returns a snapshot (copies) of every job, sorted by title.
func (r *Runner) Statuses() []*Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Status, 0, len(r.entries))
	for _, e := range r.entries {
		s := e.status
		if e.job.Enabled != nil && !s.Running {
			s.Enabled = e.job.Enabled()
		}
		out = append(out, &s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}
