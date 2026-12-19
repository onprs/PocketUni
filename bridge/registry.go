package bridge

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"

	pocketuni "github.com/onprs/PocketUni"
)

// Registry 维护跨语言边界的整数句柄到 Engine 实例的并发安全映射。
type Registry struct {
	nextID atomic.Uint64
	mu     sync.RWMutex
	items  map[uint64]*Engine
}

// NewRegistry 创建空的句柄注册表。
func NewRegistry() *Registry {
	return &Registry{
		items: make(map[uint64]*Engine),
	}
}

// CreateEngine 创建并注册新的 Engine 实例；失败时返回 handle=0 及标准错误信封。
func (r *Registry) CreateEngine(configJSON []byte, hooks HostHooks) (uint64, []byte) {
	eng, err := NewEngine(configJSON, hooks)
	if err != nil {
		return 0, MarshalError("", err)
	}
	id := r.nextID.Add(1)
	r.mu.Lock()
	r.items[id] = eng
	r.mu.Unlock()
	return id, MarshalOK("", map[string]any{"handle": id})
}

// Get 查找句柄对应的 Engine。
func (r *Registry) Get(handle uint64) (*Engine, bool) {
	if r == nil || handle == 0 {
		return nil, false
	}
	r.mu.RLock()
	eng, ok := r.items[handle]
	r.mu.RUnlock()
	return eng, ok
}

// Invoke 向指定句柄派发标准 JSON-Envelope 请求。
func (r *Registry) Invoke(ctx context.Context, handle uint64, reqJSON []byte) []byte {
	eng, ok := r.Get(handle)
	if !ok {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎句柄无效或已关闭", http.StatusGone, false))
	}
	return eng.Invoke(ctx, reqJSON)
}

// Cancel 取消指定句柄下的在途调用。
func (r *Registry) Cancel(handle uint64, callID string) bool {
	eng, ok := r.Get(handle)
	if !ok {
		return false
	}
	return eng.Cancel(callID)
}

// StartJob 在指定句柄上启动后台托管任务。
func (r *Registry) StartJob(handle uint64, method string, paramsJSON []byte) []byte {
	eng, ok := r.Get(handle)
	if !ok {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎句柄无效或已关闭", http.StatusGone, false))
	}
	return eng.StartJob(method, paramsJSON)
}

// PollEventsContext 拉取指定句柄与任务的增量事件。
func (r *Registry) PollEventsContext(ctx context.Context, handle uint64, jobID string, afterSeq, waitMS int64) []byte {
	eng, ok := r.Get(handle)
	if !ok {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎句柄无效或已关闭", http.StatusGone, false))
	}
	return eng.PollEventsContext(ctx, jobID, afterSeq, waitMS)
}

// StopJob 停止指定句柄下的后台任务。
func (r *Registry) StopJob(handle uint64, jobID string) []byte {
	eng, ok := r.Get(handle)
	if !ok {
		return MarshalError("", NewError(pocketuni.CodeRuntimeClosed, "引擎句柄无效或已关闭", http.StatusGone, false))
	}
	return eng.StopJob(jobID)
}

// SetEventSink 更新指定句柄的事件推送回调。
func (r *Registry) SetEventSink(handle uint64, sink EventSink) bool {
	eng, ok := r.Get(handle)
	if !ok {
		return false
	}
	eng.SetEventSink(sink)
	return true
}

// CloseEngine 注销并关闭指定句柄。
func (r *Registry) CloseEngine(handle uint64) bool {
	if r == nil || handle == 0 {
		return false
	}
	r.mu.Lock()
	eng, ok := r.items[handle]
	if ok {
		delete(r.items, handle)
	}
	r.mu.Unlock()
	if !ok || eng == nil {
		return false
	}
	eng.Close()
	return true
}

// CloseAll 关闭注册表中全部引擎实例。
func (r *Registry) CloseAll() {
	if r == nil {
		return
	}
	r.mu.Lock()
	all := make([]*Engine, 0, len(r.items))
	for _, eng := range r.items {
		all = append(all, eng)
	}
	r.items = make(map[uint64]*Engine)
	r.mu.Unlock()
	for _, eng := range all {
		eng.Close()
	}
}
