package main

import "time"

const (
	// Slack API関連
	maxRequestBodySize   = 1 << 20 // 1MB（Slackの推奨上限）
	signatureValidWindow = 5 * time.Minute
	slackAPITimeout      = 10 * time.Second
	slackPostMessageURL  = "https://slack.com/api/chat.postMessage"

	// 重複イベント検出（idempotency）
	eventIDCacheSize = 10000            // LRUキャッシュサイズ
	eventIDCacheTTL  = 10 * time.Minute // イベントIDの保持期間

	// サーバー関連
	defaultPort     = "8080"
	readTimeout     = 10 * time.Second
	writeTimeout    = 10 * time.Second
	shutdownTimeout = 15 * time.Second
	idleTimeout     = 120 * time.Second

	// HTTPクライアント関連
	maxIdleConns          = 100
	maxIdleConnsPerHost   = 10
	idleConnTimeout       = 90 * time.Second
	tlsHandshakeTimeout   = 5 * time.Second // TLSハンドシェイクのタイムアウト
	expectContinueTimeout = 1 * time.Second // Expect: 100-continue のタイムアウト

	// リトライ設定（Slack API Rate Limit対策）
	maxRetries     = 3
	baseRetryDelay = 1 * time.Second
)


