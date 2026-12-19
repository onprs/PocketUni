package pocketuni

import (
	"context"
	"sync"
	"time"
)

// Session 表示可序列化的登录会话快照，适用于移动端或服务端持久化存储。
type Session struct {
	Token    string `json:"token"`
	SID      int64  `json:"sid"`
	Deadline int64  `json:"deadline,omitempty"`
	Device   string `json:"device,omitempty"`
}

// Valid 判断会话是否包含必要的 token 与学校 ID。
func (s Session) Valid() bool {
	return s.Token != "" && s.SID != 0
}

// Expired 判断会话在指定时刻是否已过期。Deadline 为 0 时视为未知（返回 false）。
func (s Session) Expired(now time.Time) bool {
	if s.Deadline <= 0 {
		return false
	}
	return !now.Before(time.Unix(s.Deadline, 0))
}

// SessionStore 抽象登录会话的持久化存储，便于接入系统安全存储、数据库或本地文件。
type SessionStore interface {
	Load(ctx context.Context) (Session, error)
	Save(ctx context.Context, session Session) error
	Clear(ctx context.Context) error
}

// MemorySessionStore 是线程安全的内存会话存储实现。
type MemorySessionStore struct {
	mu      sync.RWMutex
	session Session
}

// NewMemorySessionStore 创建空的内存会话存储。
func NewMemorySessionStore() *MemorySessionStore {
	return &MemorySessionStore{}
}

// Load 读取当前保存的会话快照。
func (m *MemorySessionStore) Load(_ context.Context) (Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.session, nil
}

// Save 保存会话快照。
func (m *MemorySessionStore) Save(_ context.Context, session Session) error {
	m.mu.Lock()
	m.session = session
	m.mu.Unlock()
	return nil
}

// Clear 清空会话快照。
func (m *MemorySessionStore) Clear(_ context.Context) error {
	m.mu.Lock()
	m.session = Session{}
	m.mu.Unlock()
	return nil
}
