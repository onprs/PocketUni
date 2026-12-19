// Package sessionfile 提供跨平台的本地文件 SessionStore 实现，用于 CLI 会话复用。
package sessionfile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	pocketuni "github.com/onprs/PocketUni"
)

type persistedSession struct {
	BaseURL string            `json:"baseUrl,omitempty"`
	Session pocketuni.Session `json:"session"`
}

// Store 将 pocketuni.Session 与目标 BaseURL 以 0600 权限保存在本地 JSON 文件中。
type Store struct {
	Path    string
	BaseURL string
}

// New 创建指定路径的本地会话存储。
func New(path string) *Store {
	return &Store{Path: path}
}

// NewForBaseURL 创建绑定指定 BaseURL 的本地会话存储，切换服务端地址时自动忽略不匹配的旧缓存。
func NewForBaseURL(path, baseURL string) *Store {
	return &Store{
		Path:    path,
		BaseURL: normalizeBaseURL(baseURL),
	}
}

func normalizeBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return pocketuni.DefaultBaseURL
	}
	return trimmed
}

// DefaultPath 返回当前操作系统缓存目录下的默认会话文件路径。
func DefaultPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("pocketuni: 获取缓存目录失败: %w", err)
	}
	return filepath.Join(dir, "pocketuni", "session.json"), nil
}

// Load 读取本地会话文件；文件不存在或 BaseURL 不匹配时返回空会话且不报错。
func (s *Store) Load(_ context.Context) (pocketuni.Session, error) {
	if s == nil || s.Path == "" {
		return pocketuni.Session{}, nil
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return pocketuni.Session{}, nil
		}
		return pocketuni.Session{}, fmt.Errorf("pocketuni: 读取会话缓存失败: %w", err)
	}
	var wrapped persistedSession
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Session.Valid() {
		if s.BaseURL != "" && wrapped.BaseURL != "" && normalizeBaseURL(wrapped.BaseURL) != normalizeBaseURL(s.BaseURL) {
			return pocketuni.Session{}, nil
		}
		return wrapped.Session, nil
	}
	// 兼容旧版直接序列化 pocketuni.Session 的缓存文件。
	var legacy pocketuni.Session
	if err := json.Unmarshal(data, &legacy); err != nil {
		return pocketuni.Session{}, fmt.Errorf("pocketuni: 解析会话缓存失败: %w", err)
	}
	return legacy, nil
}

// Save 原子写入会话文件并设置 0600 权限。
func (s *Store) Save(_ context.Context, session pocketuni.Session) error {
	if s == nil || s.Path == "" {
		return nil
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("pocketuni: 创建会话目录失败: %w", err)
	}
	record := persistedSession{
		BaseURL: normalizeBaseURL(s.BaseURL),
		Session: session,
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("pocketuni: 序列化会话失败: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "session-*.tmp")
	if err != nil {
		return fmt.Errorf("pocketuni: 创建临时会话文件失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("pocketuni: 写入会话文件失败: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("pocketuni: 设置会话文件权限失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("pocketuni: 关闭会话文件失败: %w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("pocketuni: 保存会话文件失败: %w", err)
	}
	cleanup = false
	return nil
}

// Clear 删除本地会话文件；文件不存在时不报错。
func (s *Store) Clear(_ context.Context) error {
	if s == nil || s.Path == "" {
		return nil
	}
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pocketuni: 删除会话文件失败: %w", err)
	}
	return nil
}
