// Package pocketunimobile 提供面向 gomobile bind（Android AAR / iOS XCFramework）的极薄移动端门面。
//
// 导出签名严格遵守 gomobile 原生类型子集约束（int、string、[]byte、bool、error 及扁平接口/结构体），
// 全部业务契约经由 JSON-Envelope 委托给 bridge.Engine 执行，零协议重复实现。
package pocketunimobile

import (
	"bytes"
	"context"
	"net/http"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

// ABIVersion 返回统一跨端协议版本号。
func ABIVersion() int {
	return int(bridge.ABIVersion)
}

// HostTransport 允许 Android OkHttp / Cronet 或 iOS URLSession 接管底层 HTTP 请求。
type HostTransport interface {
	DoJSON(reqJSON []byte) ([]byte, error)
}

// HostSessionStore 允许移动端通过 EncryptedSharedPreferences / DataStore / Keychain 持久化会话。
type HostSessionStore interface {
	LoadJSON() ([]byte, error)
	SaveJSON(sessionJSON []byte) error
	Clear() error
}

// EventSink 接收后台抢活动任务产出的有序 JSON 事件实时推送。
// 回调内应仅执行轻量投递或入队，禁止在回调线程同步重入 Runtime.Close() 或 Runtime.SetEventSink()。
type EventSink interface {
	OnEvent(eventJSON []byte)
}

// Hooks 聚合移动端可选注入的宿主传输、会话存储与事件回调实现；任意字段均可为 nil。
type Hooks struct {
	Transport    HostTransport
	SessionStore HostSessionStore
	EventSink    EventSink
}

type transportAdapter struct {
	host HostTransport
}

func (a transportAdapter) DoJSON(reqJSON []byte) ([]byte, error) {
	resp, err := a.host.DoJSON(bytes.Clone(reqJSON))
	if err != nil {
		return nil, err
	}
	return bytes.Clone(resp), nil
}

type sessionStoreAdapter struct {
	host HostSessionStore
}

func (a sessionStoreAdapter) LoadJSON() ([]byte, error) {
	raw, err := a.host.LoadJSON()
	if err != nil {
		return nil, err
	}
	return bytes.Clone(raw), nil
}

func (a sessionStoreAdapter) SaveJSON(sessionJSON []byte) error {
	return a.host.SaveJSON(bytes.Clone(sessionJSON))
}

func (a sessionStoreAdapter) Clear() error {
	return a.host.Clear()
}

type sinkAdapter struct {
	sink EventSink
}

func (a sinkAdapter) OnEvent(eventJSON []byte) {
	a.sink.OnEvent(bytes.Clone(eventJSON))
}

// Runtime 持有单个移动端运行时实例。
type Runtime struct {
	eng *bridge.Engine
}

// NewRuntime 根据 JSON 配置创建移动端运行时（无宿主钩子）。
func NewRuntime(configJSON string) (*Runtime, error) {
	return NewRuntimeWithHooks(configJSON, nil)
}

// NewRuntimeWithHooks 根据 JSON 配置与可选宿主 Hooks 创建移动端运行时（遵循严格 JSON 校验，不允许未知字段）。
func NewRuntimeWithHooks(configJSON string, hooks *Hooks) (*Runtime, error) {
	var bridgeHooks bridge.HostHooks
	if hooks != nil {
		if hooks.Transport != nil {
			bridgeHooks.Transport = transportAdapter{host: hooks.Transport}
		}
		if hooks.SessionStore != nil {
			bridgeHooks.HostSessionStore = sessionStoreAdapter{host: hooks.SessionStore}
		}
		if hooks.EventSink != nil {
			bridgeHooks.EventSink = sinkAdapter{sink: hooks.EventSink}
		}
	}

	eng, err := bridge.NewEngine([]byte(configJSON), bridgeHooks)
	if err != nil {
		return nil, err
	}
	return &Runtime{eng: eng}, nil
}

// Invoke 在后台协程/线程同步执行一次 JSON-Envelope 请求，始终返回合法 JSON 响应信封字符串。
func (r *Runtime) Invoke(requestJSON string) string {
	return string(r.InvokeBytes([]byte(requestJSON)))
}

// InvokeBytes 执行一次 JSON-Envelope 请求并返回 UTF-8 JSON 响应字节切片。
func (r *Runtime) InvokeBytes(requestJSON []byte) []byte {
	if r == nil || r.eng == nil {
		return bridge.MarshalError("", bridge.NewError(pocketuni.CodeRuntimeClosed, "运行时未初始化或已关闭", http.StatusGone, false))
	}
	return bytes.Clone(r.eng.Invoke(context.Background(), bytes.Clone(requestJSON)))
}

// Cancel 从任意线程协作式取消指定 callID 对应的在途请求。
func (r *Runtime) Cancel(callID string) bool {
	if r == nil || r.eng == nil {
		return false
	}
	return r.eng.Cancel(callID)
}

// SetEventSink 动态替换后台任务事件推送回调，传 nil 关闭推送。
func (r *Runtime) SetEventSink(sink EventSink) {
	if r == nil || r.eng == nil {
		return
	}
	if sink == nil {
		r.eng.SetEventSink(nil)
		return
	}
	r.eng.SetEventSink(sinkAdapter{sink: sink})
}

// Close 关闭运行时并取消全部在途请求与后台任务。
func (r *Runtime) Close() {
	if r != nil && r.eng != nil {
		r.eng.Close()
	}
}
