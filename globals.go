package main

import (
	"net/http"
	"regexp"
	"sync"
)

// グローバル変数（起動時に初期化）
var (
	cfg          Config                                                  // routes.yaml の設定
	cfgMu        sync.RWMutex                                            // routes.yaml の読み書きロック
	botToken     string                                                  // Slack Bot Token
	slackClient  *http.Client                                            // Slack API用HTTPクライアント（再利用）
	mentionRE    = regexp.MustCompile(`<@[^>]+>`)                        // メンション除去用正規表現
	linkRE       = regexp.MustCompile(`<(https?://[^|>]+)(?:\|[^>]+)?>`) // Slackリンク形式 <url|text>
	eventIDCache *EventIDCache                                           // 重複イベント検出用LRUキャッシュ
	logLevel     string                                                  // ログレベル（INFO/WARN/ERROR）
)


