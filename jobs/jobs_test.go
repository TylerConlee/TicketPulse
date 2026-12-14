package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunOnceRecordsSuccessAndFailure(t *testing.T) {
	r := NewRunner()
	fail := true
	r.Register(&Job{Name: "flaky", Title: "Flaky", Every: time.Hour, Run: func(context.Context) error {
		if fail {
			return errors.New("zendesk returned 503")
		}
		return nil
	}})

	require.Error(t, r.RunOnce(context.Background(), "flaky"))
	st := r.Statuses()[0]
	assert.Equal(t, 1, st.Runs)
	assert.Equal(t, 1, st.Failures)
	assert.Equal(t, "zendesk returned 503", st.LastError)
	assert.False(t, st.Healthy())

	fail = false
	require.NoError(t, r.RunOnce(context.Background(), "flaky"))
	st = r.Statuses()[0]
	assert.Equal(t, 2, st.Runs)
	assert.True(t, st.Healthy(), "a later success clears the failure")
	assert.Equal(t, "zendesk returned 503", st.LastError, "the last error stays visible")
}

func TestRunOnceRecoversPanics(t *testing.T) {
	r := NewRunner()
	r.Register(&Job{Name: "boom", Every: time.Hour, Run: func(context.Context) error { panic("nil map") }})
	err := r.RunOnce(context.Background(), "boom")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil map")
	assert.Equal(t, 1, r.Statuses()[0].Failures)
}

func TestDisabledJobIsSkipped(t *testing.T) {
	r := NewRunner()
	var ran atomic.Int32
	r.Register(&Job{Name: "cs", Every: time.Hour, Enabled: func() bool { return false }, Run: func(context.Context) error {
		ran.Add(1)
		return nil
	}})
	require.NoError(t, r.RunOnce(context.Background(), "cs"))
	assert.Equal(t, int32(0), ran.Load())
	assert.False(t, r.Statuses()[0].Enabled)
	assert.Equal(t, 0, r.Statuses()[0].Runs)
}

func TestStartRunsAtStartAndOnTrigger(t *testing.T) {
	r := NewRunner()
	var ran atomic.Int32
	r.Register(&Job{Name: "poll", Every: time.Hour, RunAtStart: true, Run: func(context.Context) error {
		ran.Add(1)
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)

	require.Eventually(t, func() bool { return ran.Load() == 1 }, time.Second, 5*time.Millisecond)
	assert.True(t, r.Trigger("poll"))
	require.Eventually(t, func() bool { return ran.Load() == 2 }, time.Second, 5*time.Millisecond)
	assert.False(t, r.Trigger("nope"))

	st := r.Statuses()[0]
	assert.WithinDuration(t, time.Now().Add(time.Hour), st.NextRun, 5*time.Second)
}

func TestJobsNeverOverlap(t *testing.T) {
	r := NewRunner()
	release := make(chan struct{})
	var running, maxRunning atomic.Int32
	r.Register(&Job{Name: "slow", Every: time.Hour, Run: func(context.Context) error {
		n := running.Add(1)
		if n > maxRunning.Load() {
			maxRunning.Store(n)
		}
		<-release
		running.Add(-1)
		return nil
	}})
	go func() { _ = r.RunOnce(context.Background(), "slow") }()
	require.Eventually(t, func() bool { return r.Statuses()[0].Running }, time.Second, time.Millisecond)
	require.NoError(t, r.RunOnce(context.Background(), "slow")) // skipped while running
	close(release)
	require.Eventually(t, func() bool { return !r.Statuses()[0].Running }, time.Second, time.Millisecond)
	assert.Equal(t, int32(1), maxRunning.Load())
	assert.Equal(t, 1, r.Statuses()[0].Runs)
}

func TestRegisterValidation(t *testing.T) {
	r := NewRunner()
	assert.Panics(t, func() {
		r.Register(&Job{Name: "", Every: time.Second, Run: func(context.Context) error { return nil }})
	})
	assert.Panics(t, func() { r.Register(&Job{Name: "x", Run: func(context.Context) error { return nil }}) })
	r.Register(&Job{Name: "x", Every: time.Second, Run: func(context.Context) error { return nil }})
	assert.Panics(t, func() {
		r.Register(&Job{Name: "x", Every: time.Second, Run: func(context.Context) error { return nil }})
	})
}
