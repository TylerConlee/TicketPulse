package main

import (
	"sync"
	"testing"
	"time"

	"github.com/TylerConlee/TicketPulse/services"
)

// Settings changes must wake every waiter (Zendesk check, Slack check and the
// service starter), not just one of them.
func TestNotifyConfigChangeWakesAllWaiters(t *testing.T) {
	app := &App{configCh: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		ch := app.configChanged()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ch
		}()
	}
	app.notifyConfigChange()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("not every waiter was woken")
	}
}

// Services are assigned in the background while handlers read them; run with
// -race to check the accessors.
func TestAppServiceAccessorsAreRaceFree(t *testing.T) {
	app := &App{configCh: make(chan struct{})}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = app.slack()
			_ = app.cs()
			_ = app.dashboard()
		}
	}()
	go func() {
		defer wg.Done()
		app.mu.Lock()
		app.slackService = &services.SlackService{}
		app.mu.Unlock()
	}()
	wg.Wait()
	if app.slack() == nil {
		t.Fatal("slack service not visible after assignment")
	}
}
