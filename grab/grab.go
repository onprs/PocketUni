package grab

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

// Client 定义抢活动引擎依赖的最小协议客户端接口。
type Client interface {
	ListActivities(ctx context.Context, query pocketuni.ActivityListQuery) (*pocketuni.ActivityListResult, error)
	GetActivity(ctx context.Context, activityID int64) (*pocketuni.ActivityDetail, error)
	GetJoinMaterials(ctx context.Context, activityID int64) ([]pocketuni.JoinMaterialField, error)
	SubmitJoinMaterial(ctx context.Context, activityID int64, answers []pocketuni.MaterialAnswer) (*pocketuni.OperationResult, error)
	JoinRaw(ctx context.Context, activityID int64) (*pocketuni.OperationResult, error)
	Now() time.Time
	Location() *time.Location
	ParseActivityTime(value string) (time.Time, error)
}

// EventType 表示自动抢活动事件类型。
type EventType string

const (
	EventScheduled        EventType = "scheduled"
	EventJoined           EventType = "joined"
	EventSkipped          EventType = "skipped"
	EventFailed           EventType = "failed"
	EventAttemptFailed    EventType = "attempt_failed"
	EventMaterialRequired EventType = "material_required"
	EventDryRun           EventType = "dry_run"
	EventInfo             EventType = "info"
)

// Event 表示自动抢活动过程中的事件。
type Event struct {
	Type       EventType                     `json:"type"`
	Time       time.Time                     `json:"time"`
	ActivityID int64                         `json:"activityId,omitempty"`
	Name       string                        `json:"name,omitempty"`
	At         *time.Time                    `json:"at,omitempty"`
	Attempt    int                           `json:"attempt,omitempty"`
	Message    string                        `json:"message,omitempty"`
	Error      string                        `json:"error,omitempty"`
	Fields     []pocketuni.JoinMaterialField `json:"fields,omitempty"`
}

// Summary 汇总自动抢活动结果。
type Summary struct {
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

// Config 配置自动抢活动行为。
type Config struct {
	IDs                  []int64
	Query                pocketuni.ActivityListQuery
	TitleContains        []string
	ExcludeTitleContains []string
	Match                func(pocketuni.ActivityListItem) bool

	PollInterval  time.Duration
	RetryInterval time.Duration
	RetryWindow   time.Duration
	MaxAttempts   int
	PreStart      time.Duration
	JoinTimeout   time.Duration

	DryRun bool
	Once   bool

	MaterialAnswers  []pocketuni.MaterialAnswer
	MaterialProvider func(activityID int64, fields []pocketuni.JoinMaterialField) ([]pocketuni.MaterialAnswer, error)

	OnEvent func(Event)
}

func (cfg *Config) applyDefaults() {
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

type state struct {
	ID     int64
	Name   string
	Status string
}

type plan struct {
	activityID int64
	name       string
	joinStart  time.Time
	joinEnd    time.Time
	triggerAt  time.Time
	fields     []pocketuni.JoinMaterialField
	answers    []pocketuni.MaterialAnswer
}

type runner struct {
	client Client
	cfg    Config

	mu      sync.Mutex
	states  map[int64]*state
	summary Summary
	warned  map[int64]time.Time

	wg      sync.WaitGroup
	eventMu sync.Mutex
}

// Run 启动活动监控或定时抢报名流程。
func Run(ctx context.Context, client Client, cfg Config) (*Summary, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: pocketuni/grab 客户端不能为空", pocketuni.ErrInvalidArgument)
	}
	hadExplicitIDs := len(cfg.IDs) > 0
	cfg.applyDefaults()
	if hadExplicitIDs && len(cfg.IDs) == 0 {
		return nil, fmt.Errorf("%w: pocketuni/grab 指定的活动 ID 无效", pocketuni.ErrInvalidArgument)
	}
	r := &runner{
		client: client,
		cfg:    cfg,
		states: make(map[int64]*state),
		warned: make(map[int64]time.Time),
	}
	if cfg.Once {
		if len(cfg.IDs) > 0 {
			r.pollIDs(ctx)
		} else {
			r.pollList(ctx)
		}
		return r.snapshotSummary(), ctx.Err()
	}
	if len(cfg.IDs) > 0 {
		for {
			r.pollIDs(ctx)
			if r.allIDsTerminal() {
				r.wg.Wait()
				return r.snapshotSummary(), ctx.Err()
			}
			if !sleepContext(ctx, cfg.PollInterval) {
				r.wg.Wait()
				return r.snapshotSummary(), ctx.Err()
			}
		}
	}
	for {
		r.pollList(ctx)
		if !sleepContext(ctx, cfg.PollInterval) {
			r.wg.Wait()
			return r.snapshotSummary(), ctx.Err()
		}
	}
}

func (r *runner) snapshotSummary() *Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.summary
	return &s
}

func (r *runner) emit(ev Event) {
	ev.Time = r.client.Now()
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	if r.cfg.OnEvent != nil {
		r.cfg.OnEvent(ev)
	}
}

func (r *runner) inc(fn func(*Summary)) {
	r.mu.Lock()
	fn(&r.summary)
	r.mu.Unlock()
}

func (r *runner) hasState(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.states[id]
	return ok
}

func (r *runner) claim(id int64, name, status string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.states[id]; ok {
		return false
	}
	r.states[id] = &state{ID: id, Name: name, Status: status}
	r.summary.Discovered++
	return true
}

func (r *runner) claimIgnored(id int64, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.states[id]; ok {
		return
	}
	r.states[id] = &state{ID: id, Name: name, Status: "ignored"}
	r.summary.IgnoredEnded++
}

func (r *runner) finish(id int64, status string, fn func(*Summary)) {
	r.mu.Lock()
	if st, ok := r.states[id]; ok {
		st.Status = status
	}
	if fn != nil {
		fn(&r.summary)
	}
	r.mu.Unlock()
}

func (r *runner) allIDsTerminal() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.cfg.IDs {
		st, ok := r.states[id]
		if !ok {
			return false
		}
		switch st.Status {
		case "scheduled", "evaluating":
			return false
		}
	}
	return true
}

func (r *runner) warnTransient(id int64, name, message string, err error) {
	now := r.client.Now()
	r.mu.Lock()
	if last, ok := r.warned[id]; ok && now.Sub(last) < 30*time.Second {
		r.mu.Unlock()
		return
	}
	r.warned[id] = now
	r.mu.Unlock()
	r.emit(Event{
		Type:       EventFailed,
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

func (r *runner) pollIDs(ctx context.Context) {
	for _, id := range r.cfg.IDs {
		if ctx.Err() != nil {
			return
		}
		if r.hasState(id) {
			continue
		}
		detail, err := r.client.GetActivity(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if r.cfg.Once {
				if r.claim(id, "", "failed") {
					r.finish(id, "failed", func(s *Summary) { s.Failed++ })
				}
				r.emit(Event{Type: EventFailed, ActivityID: id, Message: "获取活动详情失败", Error: errString(err)})
			} else {
				r.warnTransient(id, "", "获取活动详情失败", err)
			}
			continue
		}
		r.considerDetail(ctx, id, detail)
	}
}

func (r *runner) pollList(ctx context.Context) {
	result, err := r.client.ListActivities(ctx, r.cfg.Query)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		r.warnTransient(0, "", "获取活动列表失败", err)
		return
	}
	for _, item := range result.List {
		if ctx.Err() != nil {
			return
		}
		if r.hasState(item.ID) {
			continue
		}
		if !r.matchesItem(item) {
			continue
		}
		if item.StatusName == "已结束" {
			r.claimIgnored(item.ID, item.Name)
			continue
		}
		detail, err := r.client.GetActivity(ctx, item.ID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.warnTransient(item.ID, item.Name, "获取活动详情失败", err)
			continue
		}
		r.considerDetail(ctx, item.ID, detail)
	}
}

func (r *runner) matchesItem(item pocketuni.ActivityListItem) bool {
	name := strings.ToLower(item.Name)
	for _, part := range r.cfg.TitleContains {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" && !strings.Contains(name, part) {
			return false
		}
	}
	for _, part := range r.cfg.ExcludeTitleContains {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" && strings.Contains(name, part) {
			return false
		}
	}
	if r.cfg.Match != nil && !r.cfg.Match(item) {
		return false
	}
	return true
}

func buttonEvent(detail *pocketuni.ActivityDetail) string {
	if detail == nil || len(detail.ButtonInfo) < 2 {
		return ""
	}
	return detail.ButtonInfo[1].Event
}

func (r *runner) considerDetail(ctx context.Context, id int64, detail *pocketuni.ActivityDetail) {
	base := detail.BaseInfo
	name := base.Name
	now := r.client.Now()
	ev := buttonEvent(detail)

	skip := func(reason string) {
		if !r.claim(id, name, "skipped") {
			return
		}
		r.finish(id, "skipped", func(s *Summary) { s.Skipped++ })
		r.emit(Event{
			Type:       EventSkipped,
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

	joinStart, startErr := r.client.ParseActivityTime(base.JoinStartTime)
	joinEnd, endErr := r.client.ParseActivityTime(base.JoinEndTime)
	if startErr != nil {
		if ev != "join" {
			skip("报名时间无效")
			return
		}
		joinStart = now
	}
	if endErr != nil || !joinEnd.After(joinStart) {
		joinEnd = joinStart.Add(r.cfg.RetryWindow)
	}
	if now.After(joinEnd) {
		skip("报名已截止")
		return
	}

	triggerAt := joinStart.Add(-r.cfg.PreStart)
	if triggerAt.Before(now) {
		triggerAt = now
	}
	if joinStart.Before(now) {
		triggerAt = now
	}

	fields, err := r.client.GetJoinMaterials(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if r.cfg.Once {
			if r.claim(id, name, "failed") {
				r.finish(id, "failed", func(s *Summary) { s.Failed++ })
			}
			r.emit(Event{
				Type:       EventFailed,
				ActivityID: id,
				Name:       name,
				Message:    "获取报名材料失败",
				Error:      errString(err),
			})
		} else {
			r.warnTransient(id, name, "获取报名材料失败", err)
		}
		return
	}

	var answers []pocketuni.MaterialAnswer
	if len(fields) > 0 {
		provided := r.cfg.MaterialAnswers
		if r.cfg.MaterialProvider != nil {
			provided, err = r.cfg.MaterialProvider(id, fields)
			if err != nil {
				if !r.claim(id, name, "failed") {
					return
				}
				r.finish(id, "failed", func(s *Summary) {
					s.MaterialRequired++
					s.Failed++
				})
				r.emit(Event{
					Type:       EventMaterialRequired,
					ActivityID: id,
					Name:       name,
					Message:    "准备报名材料失败",
					Error:      errString(err),
					Fields:     fields,
				})
				return
			}
		}
		answers, err = pocketuni.PrepareMaterialAnswers(fields, provided)
		if err != nil {
			if !r.claim(id, name, "failed") {
				return
			}
			r.finish(id, "failed", func(s *Summary) {
				s.MaterialRequired++
				s.Failed++
			})
			r.emit(Event{
				Type:       EventMaterialRequired,
				ActivityID: id,
				Name:       name,
				Message:    "需要填写报名材料",
				Error:      errString(err),
				Fields:     fields,
			})
			return
		}
	}

	if !r.claim(id, name, "scheduled") {
		return
	}
	p := &plan{
		activityID: id,
		name:       name,
		joinStart:  joinStart,
		joinEnd:    joinEnd,
		triggerAt:  triggerAt,
		fields:     fields,
		answers:    answers,
	}

	if r.cfg.Once && joinStart.After(now) {
		r.finish(id, "planned", func(s *Summary) { s.Scheduled++ })
		at := triggerAt
		r.emit(Event{
			Type:       EventScheduled,
			ActivityID: id,
			Name:       name,
			At:         &at,
			Message:    "活动未到报名时间，仅输出计划",
		})
		return
	}

	r.inc(func(s *Summary) { s.Scheduled++ })
	at := triggerAt
	if r.cfg.Once {
		r.runAttempt(ctx, p)
		return
	}
	r.emit(Event{
		Type:       EventScheduled,
		ActivityID: id,
		Name:       name,
		At:         &at,
		Message:    "已安排报名",
	})
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.runAttempt(ctx, p)
	}()
}

func (r *runner) runAttempt(ctx context.Context, p *plan) {
	if err := r.waitUntilContext(ctx, p.triggerAt); err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}

	if r.cfg.DryRun {
		at := r.client.Now()
		r.finish(p.activityID, "dry_run", func(s *Summary) { s.DryRun++ })
		msg := fmt.Sprintf("已到达报名时间，演练模式未提交（报名开始 %s）", p.joinStart.In(r.client.Location()).Format("2006-01-02 15:04:05"))
		r.emit(Event{
			Type:       EventDryRun,
			ActivityID: p.activityID,
			Name:       p.name,
			At:         &at,
			Message:    msg,
		})
		return
	}

	baseTime := r.client.Now()
	if baseTime.Before(p.joinStart) {
		baseTime = p.joinStart
	}
	deadline := baseTime.Add(r.cfg.RetryWindow)
	if !p.joinEnd.IsZero() && p.joinEnd.Before(deadline) {
		deadline = p.joinEnd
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
		r.inc(func(s *Summary) { s.Attempts++ })

		attemptCtx, cancel := context.WithTimeout(ctx, r.cfg.JoinTimeout)
		var (
			result *pocketuni.OperationResult
			err    error
		)
		if len(p.fields) > 0 && !materialSubmitted {
			result, err = r.client.SubmitJoinMaterial(attemptCtx, p.activityID, p.answers)
			if err == nil {
				materialSubmitted = true
			}
		}
		if err == nil {
			result, err = r.client.JoinRaw(attemptCtx, p.activityID)
		}
		cancel()

		if err == nil {
			r.finish(p.activityID, "joined", func(s *Summary) { s.Joined++ })
			msg := "报名成功"
			if result != nil && strings.TrimSpace(result.Message) != "" {
				msg = result.Message
			}
			r.emit(Event{
				Type:       EventJoined,
				ActivityID: p.activityID,
				Name:       p.name,
				Attempt:    attempt,
				Message:    msg,
			})
			return
		}

		if ctx.Err() != nil {
			return
		}

		r.emit(Event{
			Type:       EventAttemptFailed,
			ActivityID: p.activityID,
			Name:       p.name,
			Attempt:    attempt,
			Error:      errString(err),
		})

		retryable := IsRetryableError(err)
		now := r.client.Now()
		if !retryable || !now.Before(deadline) || (r.cfg.MaxAttempts > 0 && attempt >= r.cfg.MaxAttempts) {
			r.finish(p.activityID, "failed", func(s *Summary) { s.Failed++ })
			r.emit(Event{
				Type:       EventFailed,
				ActivityID: p.activityID,
				Name:       p.name,
				Attempt:    attempt,
				Error:      errString(err),
				Message:    "报名失败",
			})
			return
		}

		next := now.Add(r.cfg.RetryInterval)
		if next.After(deadline) {
			next = deadline
		}
		if !sleepContext(ctx, next.Sub(r.client.Now())) {
			return
		}
	}
}

// IsRetryableError 判断抢活动过程中的错误是否可重试，严格遵循 spec/v1/errors.md。
func IsRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var apiErr *pocketuni.APIError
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

func (r *runner) waitUntilContext(ctx context.Context, at time.Time) error {
	delay := at.Sub(r.client.Now())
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
