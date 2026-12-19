package bridge_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
	"github.com/onprs/PocketUni/pocketunitest"
)

func TestBridgeGrabJobPushAndPoll(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			101: pocketunitest.MockDetail("桥接抢活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	srv := pocketunitest.NewServer(t, state)

	var (
		mu     sync.Mutex
		pushed []bridge.JobEvent
	)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: srv.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{
		EventSink: bridge.EventSinkFunc(func(raw []byte) {
			var ev bridge.JobEvent
			if err := json.Unmarshal(raw, &ev); err == nil {
				mu.Lock()
				pushed = append(pushed, ev)
				mu.Unlock()
			}
		}),
	})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	startRaw := eng.StartJob("grab.run", []byte(`{"ids":[101],"dry_run":true,"once":true,"sync_time":true}`))
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](startRaw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("StartJob failed: %+v err=%v", started, bErr)
	}

	var allEvents []bridge.JobEvent
	afterSeq := int64(0)
	for i := 0; i < 10; i++ {
		pollRaw := eng.PollEventsContext(context.Background(), started.JobID, afterSeq, 1000)
		poll, pErr := bridge.UnmarshalEnvelope[bridge.JobPollResult](pollRaw)
		if pErr != nil {
			t.Fatalf("PollEvents failed: %v", pErr)
		}
		allEvents = append(allEvents, poll.Events...)
		afterSeq = poll.LastSeq
		if poll.Done {
			break
		}
	}

	if len(allEvents) < 2 {
		t.Fatalf("expected dry_run + completed events, got %+v", allEvents)
	}
	if allEvents[len(allEvents)-1].Type != "completed" {
		t.Fatalf("expected terminal completed event, got %+v", allEvents[len(allEvents)-1])
	}

	mu.Lock()
	pushedCount := len(pushed)
	mu.Unlock()
	if pushedCount != len(allEvents) {
		t.Fatalf("EventSink count=%d != PollEvents count=%d", pushedCount, len(allEvents))
	}
}

func TestBridgeGrabJobSingleActivityFailureDoesNotTerminateJob(t *testing.T) {
	loc := pocketuni.CSTLocation()
	now := time.Now().In(loc)
	secondStart := now.Truncate(time.Second).Add(2 * time.Second)
	state := &pocketunitest.State{
		FailJoinFirst: 1,
		FailMessage:   "人数已满",
		Details: map[int64]pocketuni.ActivityDetail{
			101: pocketunitest.MockDetail("先失败活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
			102: pocketunitest.MockDetail("后成功活动", secondStart, secondStart.Add(time.Hour), ""),
		},
	}
	srv := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: srv.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	startRaw := eng.StartJob("grab.run", []byte(`{"ids":[101,102],"once":false,"poll_interval_ms":100,"retry_window_ms":500,"retry_interval_ms":50}`))
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](startRaw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("StartJob failed: %+v err=%v", started, bErr)
	}

	var (
		allEvents        []bridge.JobEvent
		sawFailedNonTerm bool
		sawRunningAfter  bool
		sawJoined        bool
		sawCompletedTerm bool
	)
	afterSeq := int64(0)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		pollRaw := eng.PollEventsContext(context.Background(), started.JobID, afterSeq, 1000)
		poll, pErr := bridge.UnmarshalEnvelope[bridge.JobPollResult](pollRaw)
		if pErr != nil {
			t.Fatalf("PollEvents failed: %v", pErr)
		}
		for _, ev := range poll.Events {
			allEvents = append(allEvents, ev)
			if ev.Type == "failed" {
				if ev.Terminal {
					t.Fatalf("per-activity failed event must not be terminal: %+v", ev)
				}
				sawFailedNonTerm = true
			}
			if ev.Type == "joined" {
				sawJoined = true
			}
			if ev.Type == "completed" && ev.Terminal {
				sawCompletedTerm = true
			}
		}
		if sawFailedNonTerm && !poll.Done && poll.Status == "running" {
			sawRunningAfter = true
		}
		afterSeq = poll.LastSeq
		if poll.Done {
			if poll.Status != "completed" {
				t.Fatalf("expected final status completed, got %q (events=%+v)", poll.Status, allEvents)
			}
			break
		}
	}

	if !sawFailedNonTerm || !sawRunningAfter || !sawJoined || !sawCompletedTerm {
		t.Fatalf("unexpected lifecycle flags: failedNonTerm=%v runningAfter=%v joined=%v completedTerm=%v events=%+v",
			sawFailedNonTerm, sawRunningAfter, sawJoined, sawCompletedTerm, allEvents)
	}
}

func TestBridgeJobTerminalFailureUsesJobFailedEvent(t *testing.T) {
	srv := pocketunitest.NewServer(t, &pocketunitest.State{})
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: srv.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	// 传入全非法 ID，使 grab.Run 返回顶层错误，验证任务终态事件为 job_failed + terminal=true。
	startRaw := eng.StartJob("grab.run", []byte(`{"ids":[0,-1],"once":true}`))
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](startRaw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("StartJob failed: %+v err=%v", started, bErr)
	}

	var lastPoll bridge.JobPollResult
	afterSeq := int64(0)
	for i := 0; i < 10; i++ {
		pollRaw := eng.PollEventsContext(context.Background(), started.JobID, afterSeq, 1000)
		poll, pErr := bridge.UnmarshalEnvelope[bridge.JobPollResult](pollRaw)
		if pErr != nil {
			t.Fatalf("PollEvents failed: %v", pErr)
		}
		lastPoll = poll
		afterSeq = poll.LastSeq
		if poll.Done {
			break
		}
	}
	if !lastPoll.Done || lastPoll.Status != "failed" || len(lastPoll.Events) == 0 {
		t.Fatalf("expected terminal failed job poll, got %+v", lastPoll)
	}
	lastEv := lastPoll.Events[len(lastPoll.Events)-1]
	if lastEv.Type != "job_failed" || !lastEv.Terminal {
		t.Fatalf("expected terminal job_failed event, got %+v", lastEv)
	}
}

func TestBridgeCloseUnblocksPollAndRejectsClosedCalls(t *testing.T) {
	future := time.Now().Add(10 * time.Minute)
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			201: pocketunitest.MockDetail("长轮询活动", future, future.Add(time.Hour), ""),
		},
	}
	srv := pocketunitest.NewServer(t, state)
	cfgJSON, _ := json.Marshal(bridge.RuntimeConfig{
		BaseURL: srv.URL,
		Token:   pocketunitest.DefaultToken,
		SID:     pocketunitest.DefaultSID,
	})
	eng, err := bridge.NewEngine(cfgJSON, bridge.HostHooks{})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	startRaw := eng.StartJob("grab.run", []byte(`{"ids":[201],"once":false,"poll_interval_ms":5000}`))
	started, bErr := bridge.UnmarshalEnvelope[bridge.JobStartResult](startRaw)
	if bErr != nil || started.JobID == "" {
		t.Fatalf("StartJob failed: %+v err=%v", started, bErr)
	}

	pollDone := make(chan []byte, 1)
	go func() {
		pollDone <- eng.PollEventsContext(context.Background(), started.JobID, 999, 30_000)
	}()

	time.Sleep(80 * time.Millisecond)
	eng.Close()

	select {
	case <-pollDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("Engine.Close did not unblock active PollEventsContext")
	}

	if _, bErr := bridge.UnmarshalEnvelope[bridge.JobPollResult](eng.PollEventsContext(context.Background(), started.JobID, 0, 0)); bErr == nil || bErr.Code != pocketuni.CodeRuntimeClosed {
		t.Fatalf("expected runtime_closed for PollEventsContext after Close, got %+v", bErr)
	}
	if _, bErr := bridge.UnmarshalEnvelope[any](eng.StopJob(started.JobID)); bErr == nil || bErr.Code != pocketuni.CodeRuntimeClosed {
		t.Fatalf("expected runtime_closed for StopJob after Close, got %+v", bErr)
	}
	cancelRaw := eng.Invoke(context.Background(), []byte(`{"api_version":"v1","method":"bridge.cancel","payload":{"call_id":"x"}}`))
	if _, bErr := bridge.UnmarshalEnvelope[any](cancelRaw); bErr == nil || bErr.Code != pocketuni.CodeRuntimeClosed {
		t.Fatalf("expected runtime_closed for bridge.cancel after Close, got %+v", bErr)
	}
}
