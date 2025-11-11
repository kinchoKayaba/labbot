package main

import (
	"sync"
	"time"
)

// EventIDCache は重複イベント検出用のLRUキャッシュ
type EventIDCache struct {
	mu      sync.RWMutex
	entries map[string]time.Time
	maxSize int
}

// NewEventIDCache はEventIDCacheを初期化
func NewEventIDCache(maxSize int) *EventIDCache {
	return &EventIDCache{
		entries: make(map[string]time.Time, maxSize),
		maxSize: maxSize,
	}
}

// Has は指定されたevent_idが既に処理済みかチェック
func (c *EventIDCache) Has(eventID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if ts, exists := c.entries[eventID]; exists {
		// TTLチェック：古いエントリは無効
		if time.Since(ts) < eventIDCacheTTL {
			return true
		}
	}
	return false
}

// Add は新しいevent_idを記録
func (c *EventIDCache) Add(eventID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// LRUサイズ超過時は古いエントリを削除
	if len(c.entries) >= c.maxSize {
		c.evictOldest()
	}

	c.entries[eventID] = time.Now()
}

// evictOldest は最も古いエントリを削除（簡易LRU）
func (c *EventIDCache) evictOldest() {
	var oldestID string
	var oldestTime time.Time

	for id, ts := range c.entries {
		if oldestID == "" || ts.Before(oldestTime) {
			oldestID = id
			oldestTime = ts
		}
	}

	if oldestID != "" {
		delete(c.entries, oldestID)
	}
}

// CleanExpired は期限切れエントリを削除（定期実行用）
func (c *EventIDCache) CleanExpired() {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	for id, ts := range c.entries {
		if now.Sub(ts) >= eventIDCacheTTL {
			delete(c.entries, id)
		}
	}
}


