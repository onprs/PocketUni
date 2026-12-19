package pocketuni

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// GrabEventType 表示自动抢活动事件类型。
type GrabEventType string

const (
	GrabEventScheduled        GrabEventType = "scheduled"
	GrabEventJoined           GrabEventType = "joined"
	GrabEventSkipped          GrabEventType = "skipped"
	GrabEventFailed           GrabEventType = "failed"
	GrabEventAttemptFailed    GrabEventType = "attempt_failed"
	GrabEventMaterialRequired GrabEventType = "material_required"
	GrabEventDryRun           GrabEventType = "dry_run"
	GrabEventInfo             GrabEventType = "info"
)

// GrabEvent 表示自动抢活动过程中的事件。
type GrabEvent struct {
	Type       GrabEventType       `json:"type"`
	Time       time.Time           `json:"time"`
	ActivityID int64               `json:"activityId,omitempty"`
	Name       string              `json:"name,omitempty"`
	At         *time.Time          `json:"at,omitempty"`
	Attempt    int                 `json:"attempt,omitempty"`
	Message    string              `json:"message,omitempty"`
	Error      string              `json:"error,omitempty"`
	Fields     []JoinMaterialField `json:"fields,omitempty"`
}

// GrabSummary 汇总自动抢活动结果。
type GrabSummary struct {
	Discovered       int `json:"discovered"`
	Scheduled        int `json:"scheduled"`
	Joined           int `json:"joined"`
	Failed           int `json:"failed"`
	Skipped          int `json:"skipped"`
	MaterialRequired int `json:"materialRequired"`
	DryRun           int `json:"dryRun"`
	IgnoredEnded     int `json:"ignoredEnded"`
	Attempts         int `json:"attempts"`
}

// GrabConfig 配置自动抢活动行为。
type GrabConfig struct {
	// IDs 指定要抢的活动 ID；留空时轮询活动列表发现新活动。
	IDs []int64
	// Query 用于轮询活动列表（仅 IDs 为空时生效）。
	Query ActivityListQuery
	// TitleContains 要求活动名称同时包含所有子串。
	TitleContains []string
	// ExcludeTitleContains 排除名称包含任一子串的活动。
	ExcludeTitleContains []string
	// Match 是自定义列表项匹配函数。
	Match func(ActivityListItem) bool

	PollInterval  time.Duration
	RetryInterval time.Duration
	RetryWindow   time.Duration
	MaxAttempts   int
	// PreStart 允许在报名开始时间前提前唤醒并开始尝试；默认 0。
	PreStart time.Duration
	// JoinTimeout 是单次报名请求的超时时间，默认 10 秒。
	JoinTimeout time.Duration

	DryRun bool
	// Once 只执行一轮扫描；若报名已开放会完成任务，若未开放只输出计划。
	Once bool

	// MaterialAnswers 或 MaterialProvider 用于填写报名材料。
	MaterialAnswers  []MaterialAnswer
	MaterialProvider func(activityID int64, fields []JoinMaterialField) ([]MaterialAnswer, error)

	OnEvent func(GrabEvent)
}

func (cfg *GrabConfig) applyDefaults() {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = 100 * time.Millisecond
	}
	if cfg.RetryWindow <= 0 {
		cfg.RetryWindow = 5 * time.Second
	}
	if cfg.JoinTimeout <= 0 {
		cfg.JoinTimeout = 10 * time.Second
	}
	if cfg.PreStart < 0 {
		cfg.PreStart = 0
	}
	if cfg.Query.Page <= 0 {
		cfg.Query.Page = 1
	}
	if cfg.Query.Limit <= 0 {
		cfg.Query.Limit = 50
	}
	// 过滤无效 ID，去重并保持顺序。
	seen := make(map[int64]struct{}, len(cfg.IDs))
	ids := make([]int64, 0, len(cfg.IDs))
	for _, id := range cfg.IDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	cfg.IDs = ids
}

type grabState struct {
	ID     int64
	Name   string
	Status string
}

type grabPlan struct {
	activityID int64
	name       string
	joinStart  time.Time
	joinEnd    time.Time
	triggerAt  time.Time
	fields     []JoinMaterialField
	answers    []MaterialAnswer
}

type grabber struct {
	client *Client
	cfg    GrabConfig

	mu      sync.Mutex
	states  map[int64]*grabState
	summary GrabSummary
	warned  map[int64]time.Time

	wg      sync.WaitGroup
	eventMu sync.Mutex
}

// AutoGrab 监控或抢占活动报名。
func (c *Client) AutoGrab(ctx context.Context, cfg GrabConfig) (*GrabSummary, error) {
	cfg.applyDefaults()
	g := &grabber{
		client: c,
		cfg:    cfg,
		states: make(map[int64]*grabState),
		warned: make(map[int64]time.Time),
	}
	if cfg.Once {
		if len(cfg.IDs) > 0 {
			g.pollIDs(ctx)
		} else {
			g.pollList(ctx)
		}
		return g.snapshotSummary(), ctx.Err()
	}
	if len(cfg.IDs) > 0 {
		for {
			g.pollIDs(ctx)
			if g.allIDsTerminal() {
				g.wg.Wait()
				return g.snapshotSummary(), ctx.Err()
			}
			if !sleepContext(ctx, cfg.PollInterval) {
				g.wg.Wait()
				return g.snapshotSummary(), ctx.Err()
			}
		}
	}
	for {
		g.pollList(ctx)
		if !sleepContext(ctx, cfg.PollInterval) {
			g.wg.Wait()
			return g.snapshotSummary(), ctx.Err()
		}
	}
}

func (g *grabber) snapshotSummary() *GrabSummary {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.summary
	return &s
}

func (g *grabber) emit(ev GrabEvent) {
	ev.Time = time.Now()
	g.eventMu.Lock()
	defer g.eventMu.Unlock()
	if g.cfg.OnEvent != nil {
		g.cfg.OnEvent(ev)
	}
}

func (g *grabber) inc(fn func(*GrabSummary)) {
	g.mu.Lock()
	fn(&g.summary)
	g.mu.Unlock()
}

func (g *grabber) hasState(id int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.states[id]
	return ok
}

func (g *grabber) claim(id int64, name, status string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.states[id]; ok {
		return false
	}
	g.states[id] = &grabState{ID: id, Name: name, Status: status}
	g.summary.Discovered++
	return true
}

func (g *grabber) claimIgnored(id int64, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.states[id]; ok {
		return
	}
	g.states[id] = &grabState{ID: id, Name: name, Status: "ignored"}
	g.summary.IgnoredEnded++
}

func (g *grabber) finish(id int64, status string, fn func(*GrabSummary)) {
	g.mu.Lock()
	if state, ok := g.states[id]; ok {
		state.Status = status
	}
	if fn != nil {
		fn(&g.summary)
	}
	g.mu.Unlock()
}

func (g *grabber) allIDsTerminal() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, id := range g.cfg.IDs {
		state, ok := g.states[id]
		if !ok {
			return false
		}
		switch state.Status {
		case "scheduled", "evaluating":
			return false
		}
	}
	return true
}

func (g *grabber) warnTransient(id int64, name, message string, err error) {
	now := time.Now()
	g.mu.Lock()
	if last, ok := g.warned[id]; ok && now.Sub(last) < 30*time.Second {
		g.mu.Unlock()
		return
	}
	g.warned[id] = now
	g.mu.Unlock()
	g.emit(GrabEvent{
		Type:       GrabEventFailed,
		ActivityID: id,
		Name:       name,
		Message:    message,
		Error:      errString(err),
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (g *grabber) pollIDs(ctx context.Context) {
	for _, id := range g.cfg.IDs {
		if ctx.Err() != nil {
			return
		}
		if g.hasState(id) {
			continue
		}
		detail, err := g.client.GetActivity(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if g.cfg.Once {
				if g.claim(id, "", "failed") {
					g.finish(id, "failed", func(s *GrabSummary) { s.Failed++ })
				}
				g.emit(GrabEvent{Type: GrabEventFailed, ActivityID: id, Message: "获取活动详情失败", Error: errString(err)})
			} else {
				g.warnTransient(id, "", "获取活动详情失败", err)
			}
			continue
		}
		g.considerDetail(ctx, id, detail)
	}
}

func (g *grabber) pollList(ctx context.Context) {
	result, err := g.client.ListActivities(ctx, g.cfg.Query)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		g.warnTransient(0, "", "获取活动列表失败", err)
		return
	}
	for _, item := range result.List {
		if ctx.Err() != nil {
			return
		}
		if g.hasState(item.ID) {
			continue
		}
		if !g.matchesItem(item) {
			continue
		}
		if item.StatusName == "已结束" {
			g.claimIgnored(item.ID, item.Name)
			continue
		}
		detail, err := g.client.GetActivity(ctx, item.ID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			g.warnTransient(item.ID, item.Name, "获取活动详情失败", err)
			continue
		}
		g.considerDetail(ctx, item.ID, detail)
	}
}

func (g *grabber) matchesItem(item ActivityListItem) bool {
	name := strings.ToLower(item.Name)
	for _, part := range g.cfg.TitleContains {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" && !strings.Contains(name, part) {
			return false
		}
	}
	for _, part := range g.cfg.ExcludeTitleContains {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" && strings.Contains(name, part) {
			return false
		}
	}
	if g.cfg.Match != nil && !g.cfg.Match(item) {
		return false
	}
	return true
}

func buttonEvent(detail *ActivityDetail) string {
	if detail == nil || len(detail.ButtonInfo) < 2 {
		return ""
	}
	return detail.ButtonInfo[1].Event
}

func (g *grabber) considerDetail(ctx context.Context, id int64, detail *ActivityDetail) {
	base := detail.BaseInfo
	name := base.Name
	now := time.Now()
	ev := buttonEvent(detail)

	skip := func(reason string) {
		if !g.claim(id, name, "skipped") {
			return
		}
		g.finish(id, "skipped", func(s *GrabSummary) { s.Skipped++ })
		g.emit(GrabEvent{
			Type:       GrabEventSkipped,
			ActivityID: id,
			Name:       name,
			Message:    reason,
		})
	}

	if detail.UserStatus.HasJoin.Bool() {
		skip("已报名")
		return
	}
	if base.StatusName == "已结束" {
		skip("活动已结束")
		return
	}
	if base.JoinType == 3 {
		skip("活动无需报名")
		return
	}
	switch ev {
	case "cancel", "evaluate", "signIn", "signOut", "cancel_apply":
		skip("当前活动不可报名")
		return
	}
	if base.AllowUserCount > 0 && base.JoinUserCount >= base.AllowUserCount {
		skip("名额已满")
		return
	}

	joinStart, startErr := g.client.parseActivityTime(base.JoinStartTime)
	joinEnd, endErr := g.client.parseActivityTime(base.JoinEndTime)
	if startErr != nil {
		if ev != "join" {
			skip("报名时间无效")
			return
		}
		joinStart = now
	}
	if endErr != nil || !joinEnd.After(joinStart) {
		joinEnd = joinStart.Add(g.cfg.RetryWindow)
	}
	if now.After(joinEnd) {
		skip("报名已截止")
		return
	}

	triggerAt := joinStart.Add(-g.cfg.PreStart)
	if triggerAt.Before(now) {
		triggerAt = now
	}
	if joinStart.Before(now) {
		// 当前已进入报名窗口，立即触发。
		triggerAt = now
	}

	fields, err := g.client.GetJoinMaterials(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if g.cfg.Once {
			if g.claim(id, name, "failed") {
				g.finish(id, "failed", func(s *GrabSummary) { s.Failed++ })
			}
			g.emit(GrabEvent{
				Type:       GrabEventFailed,
				ActivityID: id,
				Name:       name,
				Message:    "获取报名材料失败",
				Error:      errString(err),
			})
		} else {
			g.warnTransient(id, name, "获取报名材料失败", err)
		}
		return
	}

	var answers []MaterialAnswer
	if len(fields) > 0 {
		provided := g.cfg.MaterialAnswers
		if g.cfg.MaterialProvider != nil {
			provided, err = g.cfg.MaterialProvider(id, fields)
			if err != nil {
				if !g.claim(id, name, "failed") {
					return
				}
				g.finish(id, "failed", func(s *GrabSummary) {
					s.MaterialRequired++
					s.Failed++
				})
				g.emit(GrabEvent{
					Type:       GrabEventMaterialRequired,
					ActivityID: id,
					Name:       name,
					Message:    "准备报名材料失败",
					Error:      errString(err),
					Fields:     fields,
				})
				return
			}
		}
		answers, err = prepareMaterialAnswers(fields, provided)
		if err != nil {
			if !g.claim(id, name, "failed") {
				return
			}
			g.finish(id, "failed", func(s *GrabSummary) {
				s.MaterialRequired++
			})
			g.emit(GrabEvent{
				Type:       GrabEventMaterialRequired,
				ActivityID: id,
				Name:       name,
				Message:    "需要填写报名材料",
				Error:      errString(err),
				Fields:     fields,
			})
			return
		}
	}

	if !g.claim(id, name, "scheduled") {
		return
	}
	plan := &grabPlan{
		activityID: id,
		name:       name,
		joinStart:  joinStart,
		joinEnd:    joinEnd,
		triggerAt:  triggerAt,
		fields:     fields,
		answers:    answers,
	}

	if g.cfg.Once && joinStart.After(now) {
		g.finish(id, "planned", func(s *GrabSummary) { s.Scheduled++ })
		at := triggerAt
		g.emit(GrabEvent{
			Type:       GrabEventScheduled,
			ActivityID: id,
			Name:       name,
			At:         &at,
			Message:    "活动未到报名时间，仅输出计划",
		})
		return
	}

	g.inc(func(s *GrabSummary) { s.Scheduled++ })
	at := triggerAt
	msg := "已安排报名"
	if g.cfg.Once {
		g.runAttempt(ctx, plan)
		return
	}
	g.emit(GrabEvent{
		Type:       GrabEventScheduled,
		ActivityID: id,
		Name:       name,
		At:         &at,
		Message:    msg,
	})
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		g.runAttempt(ctx, plan)
	}()
}

func (g *grabber) runAttempt(ctx context.Context, plan *grabPlan) {
	if err := waitUntilContext(ctx, plan.triggerAt); err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}

	if g.cfg.DryRun {
		at := time.Now()
		g.finish(plan.activityID, "dry_run", func(s *GrabSummary) { s.DryRun++ })
		msg := fmt.Sprintf("已到达报名时间，演练模式未提交（报名开始 %s）", plan.joinStart.In(g.client.Location()).Format("2006-01-02 15:04:05"))
		g.emit(GrabEvent{
			Type:       GrabEventDryRun,
			ActivityID: plan.activityID,
			Name:       plan.name,
			At:         &at,
			Message:    msg,
		})
		return
	}

	baseTime := time.Now()
	if baseTime.Before(plan.joinStart) {
		baseTime = plan.joinStart
	}
	deadline := baseTime.Add(g.cfg.RetryWindow)
	if !plan.joinEnd.IsZero() && plan.joinEnd.Before(deadline) {
		deadline = plan.joinEnd
	}
	if deadline.Before(baseTime) {
		deadline = baseTime
	}

	attempt := 0
	materialSubmitted := false
	for {
		if ctx.Err() != nil {
			return
		}
		attempt++
		g.inc(func(s *GrabSummary) { s.Attempts++ })

		attemptCtx, cancel := context.WithTimeout(ctx, g.cfg.JoinTimeout)
		var (
			result *OperationResult
			err    error
		)
		if len(plan.fields) > 0 && !materialSubmitted {
			result, err = g.client.SubmitJoinMaterial(attemptCtx, plan.activityID, plan.answers)
			if err == nil {
				materialSubmitted = true
			}
		}
		if err == nil {
			result, err = g.client.JoinRaw(attemptCtx, plan.activityID)
		}
		cancel()

		if err == nil {
			g.finish(plan.activityID, "joined", func(s *GrabSummary) { s.Joined++ })
			msg := "报名成功"
			if result != nil && strings.TrimSpace(result.Message) != "" {
				msg = result.Message
			}
			g.emit(GrabEvent{
				Type:       GrabEventJoined,
				ActivityID: plan.activityID,
				Name:       plan.name,
				Attempt:    attempt,
				Message:    msg,
			})
			return
		}

		if ctx.Err() != nil {
			return
		}

		g.emit(GrabEvent{
			Type:       GrabEventAttemptFailed,
			ActivityID: plan.activityID,
			Name:       plan.name,
			Attempt:    attempt,
			Error:      errString(err),
		})

		retryable := isRetryableGrabError(err)
		now := time.Now()
		if !retryable || !now.Before(deadline) || (g.cfg.MaxAttempts > 0 && attempt >= g.cfg.MaxAttempts) {
			g.finish(plan.activityID, "failed", func(s *GrabSummary) { s.Failed++ })
			g.emit(GrabEvent{
				Type:       GrabEventFailed,
				ActivityID: plan.activityID,
				Name:       plan.name,
				Attempt:    attempt,
				Error:      errString(err),
				Message:    "报名失败",
			})
			return
		}

		next := now.Add(g.cfg.RetryInterval)
		if next.After(deadline) {
			next = deadline
		}
		if !sleepContext(ctx, time.Until(next)) {
			return
		}
	}
}

func isRetryableGrabError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.HTTPStatus == 429 || apiErr.Code == 429 {
			return true
		}
		msg := strings.ToLower(apiErr.Message)
		for _, keyword := range []string{
			"未开始", "未开放", "还没开始", "尚未开始",
			"请稍后", "稍后再试", "请重试", "频繁", "繁忙",
			"too many", "系统异常", "系统错误", "网络异常", "timeout", "超时",
		} {
			if strings.Contains(msg, keyword) {
				return true
			}
		}
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, keyword := range []string{"eof", "connection reset", "connection refused", "timeout", "temporary failure"} {
		if strings.Contains(text, keyword) {
			return true
		}
	}
	return false
}

func waitUntilContext(ctx context.Context, at time.Time) error {
	delay := time.Until(at)
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
