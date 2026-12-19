package pocketuni

import (
	"context"
	"errors"
	"testing"
)

func TestClientLoginListAndAutoRelogin(t *testing.T) {
	state := &mockState{
		unauthorizedOnce: true,
		list: []ActivityListItem{
			{ID: 1, Name: "测试活动", StatusName: "已结束"},
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)

	result, err := client.ListActivities(context.Background(), ActivityListQuery{Page: 1, Limit: 1})
	if err != nil {
		t.Fatalf("ListActivities failed: %v", err)
	}
	if len(result.List) != 1 || result.List[0].ID != 1 {
		t.Fatalf("unexpected list result: %+v", result)
	}
	state.mu.Lock()
	loginCount := state.loginCount
	lastAuth := state.lastListAuth
	state.mu.Unlock()
	if loginCount != 2 {
		t.Fatalf("expected auto relogin, loginCount=%d", loginCount)
	}
	if lastAuth == "" {
		t.Fatalf("missing Authorization header")
	}
	if client.Token() != mockToken || client.SID() != mockSID {
		t.Fatalf("session not updated")
	}
}

func TestClientActivityError(t *testing.T) {
	state := &mockState{}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)
	_, err := client.GetActivity(context.Background(), 999)
	apiErr, ok := AsAPIError(err)
	if !ok || apiErr.Code != 9405 {
		t.Fatalf("expected API error 9405, got %v", err)
	}
}

func TestJoinActivityWithMaterials(t *testing.T) {
	fieldID := int64(7)
	state := &mockState{
		materials: map[int64][]JoinMaterialField{
			42: {{ID: fieldID, Title: "姓名", Type: 1, Must: 1}},
		},
	}
	server := newMockServer(t, state)
	client := newLoggedInTestClient(t, server.URL)
	ctx := context.Background()

	_, err := client.JoinActivity(ctx, 42)
	var required *MaterialsRequiredError
	if !errors.As(err, &required) {
		t.Fatalf("expected MaterialsRequiredError, got %v", err)
	}
	if len(required.Fields) != 1 || required.Fields[0].ID != fieldID {
		t.Fatalf("unexpected fields: %+v", required.Fields)
	}

	_, err = client.JoinActivity(ctx, 42, MaterialAnswer{Mid: fieldID, TextVal: "  "})
	if err == nil {
		t.Fatalf("expected required field validation error")
	}

	result, err := client.JoinActivity(ctx, 42, MaterialAnswer{Mid: fieldID, TextVal: "张三"})
	if err != nil {
		t.Fatalf("JoinActivity failed: %v", err)
	}
	if result.Message != "报名成功" {
		t.Fatalf("unexpected message: %q", result.Message)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.materialSubmissions) != 1 {
		t.Fatalf("expected 1 material submission, got %d", len(state.materialSubmissions))
	}
	if len(state.joinAttempts) != 1 {
		t.Fatalf("expected 1 join attempt, got %d", len(state.joinAttempts))
	}
	if len(state.signErrors) != 0 {
		t.Fatalf("invalid X-Sign: %v", state.signErrors)
	}
	submission := state.materialSubmissions[0]
	if got := submission["activityId"]; got != float64(42) {
		t.Fatalf("unexpected activityId: %v", got)
	}
	userInfos, ok := submission["userInfos"].([]any)
	if !ok || len(userInfos) != 1 {
		t.Fatalf("unexpected userInfos: %#v", submission["userInfos"])
	}
	first, ok := userInfos[0].(map[string]any)
	if !ok || first["textVal"] != "张三" {
		t.Fatalf("unexpected userInfo: %#v", userInfos[0])
	}
}
