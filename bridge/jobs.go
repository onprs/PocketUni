package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
)

const (
	maxJobBufferedEvents = 512
	maxRetainedJobs      = 64
	maxPollWaitMS        = 30_000
)

// GrabJobParams 是跨语言启动自动抢活动后台任务的 JSON 参数。
type GrabJobParams struct {
	IDs                  []int64                     `json:"ids,omitempty"`
	Query                pocketuni.ActivityListQuery `json:"query,omitempty"`
	TitleContains        []string                    `json:"title_contains,omitempty"`
	ExcludeTitleContains []string                    `json:"exclude_title_contains,omitempty"`
	PollIntervalMS       int64                       `json:"poll_interval_ms,omitempty"`
	RetryIntervalMS      int64                       `json:"retry_interval_ms,omitempty"`
	RetryWindowMS        int64                       `json:"retry_window_ms,omitempty"`
	MaxAttempts          int                         `json:"max_attempts,omitempty"`
	PreStartMS           int64                       `json:"pre_start_ms,omitempty"`
	JoinTimeoutMS        int64                       `json:"join_timeout_ms,omitempty"`
	SyncTime             bool                        `json:"sync_time,omitempty"`
	DryRun               bool                        `json:"dry_run,omitempty"`
	Once                 bool                        `json:"once,omitempty"`
	MaterialAnswers      []pocketuni.MaterialAnswer  `json:"material_answers,omitempty"`
}

// JobEvent 是托管异步任务产出的单条有序事件，支持推（EventSink）与拉（PollEvents/SSE）双模式消费。
// Terminal 为 true 表示该事件是后台任务的终态事件（completed / cancelled / job_failed）。
type JobEvent struct {
	Seq       int64           `json:"seq"`
	JobID     string          `json:"job_id"`
	Method    string          `json:"method"`
	Type      string          `json:"type"`
	Terminal  bool            `json:"terminal,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Error     *BridgeError    `json:"error,omitempty"`
}

// JobStartResult 是启动后台任务成功后的返回值。
type JobStartResult struct {
	JobID     string    `json:"job_id"`
	Method    string    `json:"method"`
	StartedAt time.Time `json:"started_at"`
}

// JobSummaryInfo 描述单个托管任务的状态摘要。
type JobSummaryInfo struct {
	JobID     string    `json:"job_id"`
	Method    string    `json:"method"`
	Done      bool      `json:"done"`
	Status    string    `json:"status"`
	LastSeq   int64     `json:"last_seq"`
	StartedAt time.Time `json:"started_at"`
}

// JobPollResult 是 PollEvents 的返回值。
type JobPollResult struct {
	JobID     string     `json:"job_id"`
	Method    string     `json:"method"`
	Done      bool       `json:"done"`
	Status    string     `json:"status"`
	OldestSeq int64      `json:"oldest_seq"`
	LastSeq   int64      `json:"last_seq"`
	Truncated bool       `json:"truncated"`
	Events    []JobEvent `json:"events"`
}

type managedJob struct {
	id        string
	method    string
	startedAt time.Time
	cancel    context.CancelFunc

	mu      sync.Mutex
	events  []JobEvent
	lastSeq int64
	done    bool
	status  string
	notify  chan struct{}
}

func newManagedJob(id, method string, cancel context.CancelFunc) *managedJob {
	return &managedJob{
		id:        id,
		method:    method,
		startedAt: time.Now().UTC(),
		cancel:    cancel,
		status:    "running",
		notify:    make(chan struct{}),
	}
}

func (j *managedJob) emitEvent(eventType string, payload any, bridgeErr *BridgeError, sink EventSink) JobEvent {
	return j.emit(eventType, "", false, payload, bridgeErr, sink)
}

func (j *managedJob) emitTerminal(eventType, status string, payload any, bridgeErr *BridgeError, sink EventSink) JobEvent {
	return j.emit(eventType, status, true, payload, bridgeErr, sink)
}

func (j *managedJob) emit(eventType, terminalStatus string, terminal bool, payload any, bridgeErr *BridgeError, sink EventSink) JobEvent {
	var raw json.RawMessage
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	j.mu.Lock()
	j.lastSeq++
	ev := JobEvent{
		Seq:       j.lastSeq,
		JobID:     j.id,
		Method:    j.method,
		Type:      eventType,
		Terminal:  terminal,
		Timestamp: time.Now().UTC(),
		Payload:   raw,
		Error:     bridgeErr,
	}
	j.events = append(j.events, ev)
	if len(j.events) > maxJobBufferedEvents {
		j.events = j.events[len(j.events)-maxJobBufferedEvents:]
	}
	if terminal {
		j.done = true
		if terminalStatus != "" {
			j.status = terminalStatus
		} else {
			j.status = eventType
		}
	}
	close(j.notify)
	j.notify = make(chan struct{})
	j.mu.Unlock()

	if sink != nil {
		if encoded, err := json.Marshal(ev); err == nil {
			sink.OnEvent(encoded)
		}
	}
	return ev
}

func (j *managedJob) poll(ctx context.Context, afterSeq, waitMS int64) JobPollResult {
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > maxPollWaitMS {
		waitMS = maxPollWaitMS
	}
	deadline := time.Now().Add(time.Duration(waitMS) * time.Millisecond)
	for {
		j.mu.Lock()
		var collected []JobEvent
		for _, ev := range j.events {
			if ev.Seq > afterSeq {
				collected = append(collected, ev)
			}
		}
		done := j.done
		status := j.status
		lastSeq := j.lastSeq
		oldestSeq := int64(0)
		if len(j.events) > 0 {
			oldestSeq = j.events[0].Seq
		}
		truncated := oldestSeq > 1 && oldestSeq > afterSeq+1
		ch := j.notify
		j.mu.Unlock()

		if len(collected) > 0 || done || waitMS == 0 || ctx.Err() != nil {
			if collected == nil {
				collected = []JobEvent{}
			}
			return JobPollResult{
				JobID:     j.id,
				Method:    j.method,
				Done:      done,
				Status:    status,
				OldestSeq: oldestSeq,
				LastSeq:   lastSeq,
				Truncated: truncated,
				Events:    collected,
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return JobPollResult{
				JobID:     j.id,
				Method:    j.method,
				Done:      done,
				Status:    status,
				OldestSeq: oldestSeq,
				LastSeq:   lastSeq,
				Truncated: truncated,
				Events:    []JobEvent{},
			}
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-ch:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// StartJob 启动指定类型的后台托管任务并返回标准 JSON 响应信封。
func (e *Engine) StartJob(method string, paramsJSON []byte) []byte {
	if !e.acquireActive() {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎未初始化或已关闭", http.StatusGone, false))
	}
	defer e.wg.Done()
	if method != "grab.run" && method != "grab.start" {
		return MarshalError("", NewError(pocketuni.CodeUnknownMethod, "不支持的后台任务方法: "+method, http.StatusNotFound, false))
	}
	res, err := e.startGrabJob(paramsJSON)
	if err != nil {
		return MarshalError("", err)
	}
	return MarshalOK("", res)
}

// PollEventsContext 按序号长轮询后台任务事件并返回标准 JSON 响应信封。
func (e *Engine) PollEventsContext(ctx context.Context, jobID string, afterSeq, waitMS int64) []byte {
	if !e.acquireActive() {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎未初始化或已关闭", http.StatusGone, false))
	}
	defer e.wg.Done()
	if ctx == nil {
		ctx = context.Background()
	}
	pollCtx, cancel := context.WithCancel(ctx)
	stopBase := context.AfterFunc(e.baseCtx, cancel)
	defer func() {
		stopBase()
		cancel()
	}()
	res, err := e.pollJob(pollCtx, jobID, afterSeq, waitMS)
	if err != nil {
		return MarshalError("", err)
	}
	return MarshalOK("", res)
}

// StopJob 取消正在运行的后台任务并返回标准 JSON 响应信封。
func (e *Engine) StopJob(jobID string) []byte {
	if !e.acquireActive() {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎未初始化或已关闭", http.StatusGone, false))
	}
	defer e.wg.Done()
	res, err := e.stopJob(jobID)
	if err != nil {
		return MarshalError("", err)
	}
	return MarshalOK("", res)
}

func (e *Engine) startGrabJob(payload []byte) (*JobStartResult, error) {
	var params GrabJobParams
	if err := decodePayload(payload, &params); err != nil {
		return nil, err
	}

	e.lifeMu.RLock()
	if e.closed {
		e.lifeMu.RUnlock()
		return nil, NewError(pocketuni.CodeRuntimeClosed, "引擎已关闭", http.StatusGone, false)
	}
	e.wg.Add(1)
	e.lifeMu.RUnlock()

	jobID := "job-" + strconv.FormatUint(e.seqGen.Add(1), 10)
	jobCtx, jobCancel := context.WithCancel(e.baseCtx)
	job := newManagedJob(jobID, "grab.run", jobCancel)

	e.jobsMu.Lock()
	e.jobs[jobID] = job
	e.jobOrder = append(e.jobOrder, jobID)
	e.pruneCompletedJobsLocked()
	e.jobsMu.Unlock()

	cfg := grab.Config{
		IDs:                  params.IDs,
		Query:                params.Query,
		TitleContains:        params.TitleContains,
		ExcludeTitleContains: params.ExcludeTitleContains,
		PollInterval:         time.Duration(params.PollIntervalMS) * time.Millisecond,
		RetryInterval:        time.Duration(params.RetryIntervalMS) * time.Millisecond,
		RetryWindow:          time.Duration(params.RetryWindowMS) * time.Millisecond,
		MaxAttempts:          params.MaxAttempts,
		PreStart:             time.Duration(params.PreStartMS) * time.Millisecond,
		JoinTimeout:          time.Duration(params.JoinTimeoutMS) * time.Millisecond,
		DryRun:               params.DryRun,
		Once:                 params.Once,
		MaterialAnswers:      params.MaterialAnswers,
		OnEvent: func(ev grab.Event) {
			job.emitEvent(string(ev.Type), ev, nil, e.eventSink())
		},
	}

	go func() {
		defer e.wg.Done()
		defer jobCancel()

		if params.SyncTime {
			if offset, err := e.client.CalibrateTime(jobCtx); err == nil {
				job.emitEvent("clock_calibrated", map[string]any{"offset_ms": offset.Milliseconds()}, nil, e.eventSink())
			}
		}

		summary, err := grab.Run(jobCtx, e.client, cfg)
		switch {
		case err == nil:
			job.emitTerminal("completed", "completed", map[string]any{"summary": summary}, nil, e.eventSink())
		case errors.Is(err, context.Canceled):
			job.emitTerminal("cancelled", "cancelled", map[string]any{"summary": summary}, NormalizeError(err), e.eventSink())
		default:
			job.emitTerminal("job_failed", "failed", map[string]any{"summary": summary}, NormalizeError(err), e.eventSink())
		}
	}()

	return &JobStartResult{
		JobID:     jobID,
		Method:    job.method,
		StartedAt: job.startedAt,
	}, nil
}

func (e *Engine) stopJob(jobID string) (map[string]any, error) {
	if jobID == "" {
		return nil, NewError(pocketuni.CodeInvalidRequest, "job_id 不能为空", http.StatusBadRequest, false)
	}
	e.jobsMu.Lock()
	job, ok := e.jobs[jobID]
	e.jobsMu.Unlock()
	if !ok {
		return nil, NewError(pocketuni.CodeJobNotFound, "未找到任务: "+jobID, http.StatusNotFound, false)
	}
	job.cancel()
	return map[string]any{"job_id": jobID, "stopped": true}, nil
}

func (e *Engine) pollJob(ctx context.Context, jobID string, afterSeq, waitMS int64) (*JobPollResult, error) {
	if jobID == "" {
		return nil, NewError(pocketuni.CodeInvalidRequest, "job_id 不能为空", http.StatusBadRequest, false)
	}
	e.jobsMu.Lock()
	job, ok := e.jobs[jobID]
	e.jobsMu.Unlock()
	if !ok {
		return nil, NewError(pocketuni.CodeJobNotFound, "未找到任务: "+jobID, http.StatusNotFound, false)
	}
	res := job.poll(ctx, afterSeq, waitMS)
	return &res, nil
}

func (e *Engine) listJobs() []JobSummaryInfo {
	e.jobsMu.Lock()
	defer e.jobsMu.Unlock()
	out := make([]JobSummaryInfo, 0, len(e.jobOrder))
	for _, id := range e.jobOrder {
		job, ok := e.jobs[id]
		if !ok {
			continue
		}
		job.mu.Lock()
		out = append(out, JobSummaryInfo{
			JobID:     job.id,
			Method:    job.method,
			Done:      job.done,
			Status:    job.status,
			LastSeq:   job.lastSeq,
			StartedAt: job.startedAt,
		})
		job.mu.Unlock()
	}
	return out
}

func (e *Engine) pruneCompletedJobsLocked() {
	if len(e.jobOrder) <= maxRetainedJobs {
		return
	}
	kept := make([]string, 0, len(e.jobOrder))
	excess := len(e.jobOrder) - maxRetainedJobs
	for _, id := range e.jobOrder {
		job := e.jobs[id]
		if excess > 0 && job != nil {
			job.mu.Lock()
			done := job.done
			job.mu.Unlock()
			if done {
				delete(e.jobs, id)
				excess--
				continue
			}
		}
		kept = append(kept, id)
	}
	e.jobOrder = kept
}
