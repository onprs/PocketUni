package pocketuni

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAutoGrabRetriesAndJoins(t *testing.T) {
	loc := mockCST()
	target := time.Now().In(loc).Truncate(time.Second).Add(2 * time.Second)
	state := &mockState{
		failJoinFirst: 1,
		failMessage:   "报名未开始",
		details: map[int64]ActivityDetail{
			101: mockDetail(101, "目标活动", target, target.Add(10*time.Second), ""),
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)

	var events []GrabEvent
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	summary, err := client.AutoGrab(ctx, GrabConfig{
		IDs:           []int64{101},
		PollInterval:  100 * time.Millisecond,
		RetryInterval: 30 * time.Millisecond,
		RetryWindow:   2 * time.Second,
		OnEvent: func(ev GrabEvent) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("AutoGrab failed: %v", err)
	}
	if summary.Discovered != 1 || summary.Scheduled != 1 || summary.Joined != 1 || summary.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", summary.Attempts)
	}
	state.mu.Lock()
	attempts := append([]mockJoinCall(nil), state.joinAttempts...)
	signErrors := append([]string(nil), state.signErrors...)
	state.mu.Unlock()
	if len(signErrors) != 0 {
		t.Fatalf("invalid X-Sign: %v", signErrors)
	}
	if len(attempts) != 2 {
		t.Fatalf("expected 2 join requests, got %d", len(attempts))
	}
	if attempts[0].At.Before(target.Add(-100 * time.Millisecond)) {
		t.Fatalf("join attempted too early: %s < %s", attempts[0].At, target)
	}
	var scheduled, failedAttempt, joined bool
	for _, ev := range events {
		switch ev.Type {
		case GrabEventScheduled:
			scheduled = true
		case GrabEventAttemptFailed:
			failedAttempt = true
		case GrabEventJoined:
			joined = true
		}
	}
	if !scheduled || !failedAttempt || !joined {
		t.Fatalf("missing events: scheduled=%v attempt_failed=%v joined=%v events=%+v", scheduled, failedAttempt, joined, events)
	}
}

func TestAutoGrabDryRunOnce(t *testing.T) {
	now := time.Now()
	state := &mockState{
		details: map[int64]ActivityDetail{
			202: mockDetail(202, "演练活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)

	var events []GrabEvent
	summary, err := client.AutoGrab(context.Background(), GrabConfig{
		IDs:    []int64{202},
		Once:   true,
		DryRun: true,
		OnEvent: func(ev GrabEvent) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("AutoGrab failed: %v", err)
	}
	state.mu.Lock()
	joinCount := len(state.joinAttempts)
	state.mu.Unlock()
	if joinCount != 0 {
		t.Fatalf("dry run must not send join request")
	}
	if summary.DryRun != 1 || summary.Joined != 0 || summary.Scheduled != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	foundDryRun := false
	for _, ev := range events {
		if ev.Type == GrabEventDryRun {
			foundDryRun = true
		}
	}
	if !foundDryRun {
		t.Fatalf("expected dry_run event, got %+v", events)
	}
}

func TestAutoGrabListModeOncePlansFuture(t *testing.T) {
	future := time.Now().Add(time.Hour)
	state := &mockState{
		list: []ActivityListItem{
			{ID: 301, Name: "候选已结束活动", StatusName: "已结束"},
			{ID: 302, Name: "候选待开始活动", StatusName: "未开始"},
			{ID: 303, Name: "无关活动", StatusName: "未开始"},
		},
		details: map[int64]ActivityDetail{
			302: mockDetail(302, "候选待开始活动", future, future.Add(10*time.Minute), ""),
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)
	var events []GrabEvent
	summary, err := client.AutoGrab(context.Background(), GrabConfig{
		Once:          true,
		TitleContains: []string{"候选"},
		OnEvent: func(ev GrabEvent) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("AutoGrab failed: %v", err)
	}
	if summary.IgnoredEnded != 1 || summary.Discovered != 1 || summary.Scheduled != 1 || summary.Joined != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(events) != 1 || events[0].Type != GrabEventScheduled || events[0].ActivityID != 302 {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestAutoGrabMaterialRequired(t *testing.T) {
	now := time.Now()
	state := &mockState{
		details: map[int64]ActivityDetail{
			401: mockDetail(401, "材料活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
		materials: map[int64][]JoinMaterialField{
			401: {{ID: 9, Title: "学号", Type: 1, Must: 1}},
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)
	var events []GrabEvent
	summary, err := client.AutoGrab(context.Background(), GrabConfig{
		IDs:    []int64{401},
		Once:   true,
		DryRun: true,
		OnEvent: func(ev GrabEvent) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("AutoGrab failed: %v", err)
	}
	if summary.MaterialRequired != 1 || summary.Joined != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	state.mu.Lock()
	joinCount := len(state.joinAttempts)
	state.mu.Unlock()
	if joinCount != 0 {
		t.Fatalf("material flow must not join before materials are provided")
	}
	if len(events) != 1 || events[0].Type != GrabEventMaterialRequired || len(events[0].Fields) != 1 {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestIsRetryableGrabError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"not-started", &APIError{Code: 500, Message: "报名未开始"}, true},
		{"too-many", &APIError{Code: 500, Message: "操作过于频繁"}, true},
		{"ended", &APIError{Code: 500, Message: "活动已结束"}, false},
		{"not-found", &APIError{Code: 9405, Message: "活动不存在"}, false},
		{"update-app", &APIError{Code: 500, Message: "请更新到最新版本"}, false},
		{"timeout", context.DeadlineExceeded, true},
		{"canceled", context.Canceled, false},
		{"eof", errors.New("unexpected EOF"), true},
	}
	for _, tc := range cases {
		if got := isRetryableGrabError(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
