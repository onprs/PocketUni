package grab_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
	"github.com/onprs/PocketUni/pocketunitest"
)

func TestRunRetriesAndJoins(t *testing.T) {
	loc := pocketuni.CSTLocation()
	target := time.Now().In(loc).Truncate(time.Second).Add(2 * time.Second)
	state := &pocketunitest.State{
		FailJoinFirst: 1,
		FailMessage:   "报名未开始",
		Details: map[int64]pocketuni.ActivityDetail{
			101: pocketunitest.MockDetail("目标活动", target, target.Add(10*time.Second), ""),
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketunitest.NewLoggedInClient(t, server.URL)

	var events []grab.Event
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	summary, err := grab.Run(ctx, client, grab.Config{
		IDs:           []int64{101},
		PollInterval:  100 * time.Millisecond,
		RetryInterval: 30 * time.Millisecond,
		RetryWindow:   2 * time.Second,
		OnEvent: func(ev grab.Event) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("grab.Run failed: %v", err)
	}
	if summary.Discovered != 1 || summary.Scheduled != 1 || summary.Joined != 1 || summary.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", summary.Attempts)
	}
	state.Mu.Lock()
	attempts := append([]pocketunitest.JoinCall(nil), state.JoinAttempts...)
	signErrors := append([]string(nil), state.SignErrors...)
	state.Mu.Unlock()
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
		case grab.EventScheduled:
			scheduled = true
		case grab.EventAttemptFailed:
			failedAttempt = true
		case grab.EventJoined:
			joined = true
		}
	}
	if !scheduled || !failedAttempt || !joined {
		t.Fatalf("missing events: scheduled=%v attempt_failed=%v joined=%v", scheduled, failedAttempt, joined)
	}
}

func TestRunRespectsClockOffset(t *testing.T) {
	serverNow := time.Now().Add(time.Hour)
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			501: pocketunitest.MockDetail("时钟校准活动", serverNow.Add(-time.Minute), serverNow.Add(10*time.Minute), "join"),
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketuni.NewClient(pocketuni.Config{
		BaseURL:     server.URL,
		ClockOffset: time.Hour,
	})
	if _, err := client.Login(context.Background(), pocketuni.LoginRequest{
		UserName: "user",
		Password: "pass",
		SID:      pocketunitest.DefaultSID,
	}); err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	summary, err := grab.Run(context.Background(), client, grab.Config{
		IDs:    []int64{501},
		Once:   true,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("grab.Run failed: %v", err)
	}
	if summary.DryRun != 1 {
		t.Fatalf("expected immediate dry_run trigger with clock offset, got %+v", summary)
	}
}

func TestRunDryRunOnce(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			202: pocketunitest.MockDetail("演练活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketunitest.NewLoggedInClient(t, server.URL)

	var events []grab.Event
	summary, err := grab.Run(context.Background(), client, grab.Config{
		IDs:    []int64{202},
		Once:   true,
		DryRun: true,
		OnEvent: func(ev grab.Event) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("grab.Run failed: %v", err)
	}
	if summary.DryRun != 1 || summary.Joined != 0 || summary.Scheduled != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(events) == 0 || events[0].Type != grab.EventDryRun {
		t.Fatalf("expected dry_run event, got %+v", events)
	}
}

func TestRunRejectsAllInvalidIDsWithoutListing(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		List: []pocketuni.ActivityListItem{{ID: 101, Name: "列表活动"}},
		Details: map[int64]pocketuni.ActivityDetail{
			101: pocketunitest.MockDetail("列表活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketunitest.NewLoggedInClient(t, server.URL)

	_, err := grab.Run(context.Background(), client, grab.Config{
		IDs:    []int64{0, -5},
		Once:   true,
		DryRun: true,
	})
	if !errors.Is(err, pocketuni.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for all-invalid IDs, got %v", err)
	}
	state.Mu.Lock()
	lastPath := state.LastPath
	state.Mu.Unlock()
	if lastPath == "/apis/activity/list" {
		t.Fatalf("must not fall back to listing activities when explicit IDs are all invalid")
	}
}

func TestRunMaterialRequiredCountsAsFailed(t *testing.T) {
	now := time.Now()
	state := &pocketunitest.State{
		Details: map[int64]pocketuni.ActivityDetail{
			303: pocketunitest.MockDetail("材料活动", now.Add(-time.Minute), now.Add(time.Hour), "join"),
		},
		Materials: map[int64][]pocketuni.JoinMaterialField{
			303: {{ID: 7, Title: "姓名", Type: 1, Must: 1}},
		},
	}
	server := pocketunitest.NewServer(t, state)
	client := pocketunitest.NewLoggedInClient(t, server.URL)

	var gotMatEvent bool
	summary, err := grab.Run(context.Background(), client, grab.Config{
		IDs:  []int64{303},
		Once: true,
		OnEvent: func(ev grab.Event) {
			if ev.Type == grab.EventMaterialRequired {
				gotMatEvent = true
			}
		},
	})
	if err != nil {
		t.Fatalf("grab.Run failed: %v", err)
	}
	if !gotMatEvent {
		t.Fatalf("expected EventMaterialRequired")
	}
	if summary.MaterialRequired != 1 || summary.Failed != 1 || summary.Joined != 0 {
		t.Fatalf("expected MaterialRequired=1 and Failed=1, got %+v", summary)
	}
}

func TestConformanceGrabRetryVector(t *testing.T) {
	path := filepath.Join("..", "spec", "v1", "vectors", "grab_retry.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read grab_retry vector: %v", err)
	}
	var vec struct {
		Cases []struct {
			Name            string `json:"name"`
			Kind            string `json:"kind"`
			Code            int    `json:"code"`
			HTTPStatus      int    `json:"httpStatus"`
			Message         string `json:"message"`
			ExpectRetryable bool   `json:"expectRetryable"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &vec); err != nil {
		t.Fatalf("unmarshal grab_retry vector: %v", err)
	}

	for _, tc := range vec.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var testErr error
			switch tc.Kind {
			case "api":
				testErr = &pocketuni.APIError{Code: tc.Code, HTTPStatus: tc.HTTPStatus, Message: tc.Message}
			case "timeout":
				testErr = context.DeadlineExceeded
			case "canceled":
				testErr = context.Canceled
			case "error_text":
				testErr = errors.New(tc.Message)
			default:
				t.Fatalf("unknown case kind: %s", tc.Kind)
			}
			if got := grab.IsRetryableError(testErr); got != tc.ExpectRetryable {
				t.Errorf("%s: got %v, want %v", tc.Name, got, tc.ExpectRetryable)
			}
		})
	}
}
