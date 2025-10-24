package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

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

// Config はroutes.yamlの構造を表す
type Config struct {
	Links []LinkEntry `yaml:"links"`
}

// LinkEntry はキーワードとURLのマッピング
type LinkEntry struct {
	Keywords []string `yaml:"keywords"`
	URL      string   `yaml:"url"`
	Note     string   `yaml:"note"`
}

// loadRoutes はroutes.yamlを読み込む
// エラー時は起動を中断すべき重要な処理
func loadRoutes(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("failed to read routes file: %w", err)
	}

	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("failed to parse routes YAML: %w", err)
	}

	// バリデーション：最低1つのリンクが必要
	if len(c.Links) == 0 {
		return Config{}, fmt.Errorf("routes.yaml must contain at least one link")
	}

	return c, nil
}

// normalize はユーザー入力テキストを正規化する（強化版）
// - Unicode NFKC正規化（全角英数→半角、合字分解等）
// - Slackリンク形式 <url|text> → URLを除去
// - メンション除去は呼び出し側で実施済み
// - 小文字化（case-insensitive検索用）
// - よくある語尾（「ください」等）の除去
func normalize(s string) string {
	// Slackリンク形式を除去: <https://example.com|example> → ""
	s = linkRE.ReplaceAllString(s, "")

	// Unicode NFKC正規化（全角英数→半角、カタカナ統一等）
	// Go標準にはないが、簡易実装として主要な全角→半角変換
	s = normalizeWidth(s)

	// 小文字化
	s = strings.ToLower(s)

	// 全角スペース→半角
	s = strings.ReplaceAll(s, "　", " ")
	s = strings.TrimSpace(s)

	// よくある丁寧語・依頼表現の語尾を削除
	suffixes := []string{"ください", "下さい", "くれ", "お願い", "おねがい", "教えて", "おしえて"}
	for _, suf := range suffixes {
		s = strings.TrimSuffix(s, suf)
	}

	return strings.TrimSpace(s)
}

// normalizeWidth は全角英数字を半角に変換（簡易NFKC）
func normalizeWidth(s string) string {
	var result strings.Builder
	result.Grow(len(s))

	for _, r := range s {
		// 全角英数字（０-９、Ａ-Ｚ、ａ-ｚ）を半角に変換
		if r >= '０' && r <= '９' {
			result.WriteRune(r - '０' + '0')
		} else if r >= 'Ａ' && r <= 'Ｚ' {
			result.WriteRune(r - 'Ａ' + 'A')
		} else if r >= 'ａ' && r <= 'ｚ' {
			result.WriteRune(r - 'ａ' + 'a')
		} else {
			result.WriteRune(r)
		}
	}

	return result.String()
}

// shouldLog は現在のログレベルでログを出力すべきか判定
func shouldLog(level string) bool {
	levels := map[string]int{"INFO": 1, "WARN": 2, "ERROR": 3, "FATAL": 4}
	currentLevel := levels[logLevel]
	targetLevel := levels[level]
	return targetLevel >= currentLevel
}

// logInfo はINFOレベルのログを出力
func logInfo(format string, args ...interface{}) {
	if shouldLog("INFO") {
		log.Printf("[INFO] "+format, args...)
	}
}

// logWarn はWARNレベルのログを出力
func logWarn(format string, args ...interface{}) {
	if shouldLog("WARN") {
		log.Printf("[WARN] "+format, args...)
	}
}

// logError はERRORレベルのログを出力
func logError(format string, args ...interface{}) {
	if shouldLog("ERROR") {
		log.Printf("[ERROR] "+format, args...)
	}
}

// verifySlackSignature はSlack Request署名検証を実施
// https://api.slack.com/authentication/verifying-requests-from-slack
//
// セキュリティ対策：
// 1. タイムスタンプチェック（リプレイアタック防止）
// 2. HMAC-SHA256 署名検証（改ざん検知）
func verifySlackSignature(signingSecret string, r *http.Request, body []byte) bool {
	timestamp := r.Header.Get("X-Slack-Request-Timestamp")
	signature := r.Header.Get("X-Slack-Signature")

	// ヘッダーが存在しない場合は検証失敗
	if timestamp == "" || signature == "" {
		log.Printf("[WARN] Missing signature headers: timestamp=%q signature=%q", timestamp, signature)
		return false
	}

	// タイムスタンプをUnix時刻に変換
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		log.Printf("[WARN] Invalid timestamp format: %q", timestamp)
		return false
	}

	// リプレイアタック対策：5分以上前のリクエストは拒否
	age := time.Now().Unix() - ts
	if age > int64(signatureValidWindow.Seconds()) {
		log.Printf("[WARN] Request too old: age=%ds (max=%ds)", age, int64(signatureValidWindow.Seconds()))
		return false
	}
	if age < -60 { // 未来のタイムスタンプも拒否（1分の誤差は許容）
		log.Printf("[WARN] Request from future: age=%ds", age)
		return false
	}

	// 署名ベース文字列を生成: "v0:timestamp:body"
	baseString := fmt.Sprintf("v0:%s:%s", timestamp, string(body))

	// HMAC-SHA256で署名を計算
	mac := hmac.New(sha256.New, []byte(signingSecret))
	mac.Write([]byte(baseString))
	computed := "v0=" + hex.EncodeToString(mac.Sum(nil))

	// タイミング攻撃対策：hmac.Equalで定数時間比較
	if !hmac.Equal([]byte(computed), []byte(signature)) {
		log.Printf("[WARN] Signature mismatch")
		return false
	}

	return true
}

// EventsAPIEvent はSlack Events APIの最上位イベント構造
// typeフィールドで以下を判別：
// - "url_verification": 初回検証（challengeを返す）
// - "event_callback": 実際のイベント（eventフィールドに本体）
type EventsAPIEvent struct {
	Type      string          `json:"type"`
	Challenge string          `json:"challenge,omitempty"` // url_verification時のみ
	Event     json.RawMessage `json:"event,omitempty"`     // event_callback時の本体
	EventID   string          `json:"event_id,omitempty"`  // 重複検出用（event_callback時のみ）
}

// MessageEvent はmessage.imイベントの構造
// https://api.slack.com/events/message.im
type MessageEvent struct {
	Type        string      `json:"type"`              // "message"
	ChannelType string      `json:"channel_type"`      // "im" (DM)
	Channel     string      `json:"channel"`           // チャンネルID（返信先）
	User        string      `json:"user"`              // 送信ユーザーID
	Text        string      `json:"text"`              // メッセージ本文
	BotID       string      `json:"bot_id,omitempty"`  // Bot発言時のみ（ループ防止用）
	SubType     string      `json:"subtype,omitempty"` // 編集等のサブタイプ
	Files       []SlackFile `json:"files,omitempty"`   // 添付ファイル（将来拡張用）
}

// SlackFile は添付ファイルの構造（将来拡張用）
type SlackFile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Mimetype   string `json:"mimetype"`
	Filetype   string `json:"filetype"`
	URLPrivate string `json:"url_private"`
}

// SlackAPIResponse はSlack API共通レスポンス
type SlackAPIResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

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

// eventsHandler handles Slack Events API (POST /events)
func eventsHandler(w http.ResponseWriter, r *http.Request) {
	// Content-Type チェック（Slackはapplication/jsonを送る）
	contentType := r.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		logWarn("Invalid Content-Type: %q", contentType)
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}

	// リクエストボディをサイズ制限付きで読み込み（DoS対策）
	limited := io.LimitReader(r.Body, maxRequestBodySize)
	body, err := io.ReadAll(limited)
	if err != nil {
		logError("Failed to read request body: %v", err)
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// JSONパース
	var evt EventsAPIEvent
	if err := json.Unmarshal(body, &evt); err != nil {
		logError("Invalid JSON: %v", err)
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	// URL Verification（初回設定時のみ）
	// 署名検証の前に処理することで、ローカルテストも可能
	if evt.Type == "url_verification" {
		logInfo("URL verification request received")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(evt.Challenge))
		return
	}

	// 通常イベントは署名検証必須
	signingSecret := os.Getenv("SLACK_SIGNING_SECRET")
	if signingSecret == "" {
		logError("SLACK_SIGNING_SECRET is not set")
		http.Error(w, "server config error", http.StatusInternalServerError)
		return
	}

	if !verifySlackSignature(signingSecret, r, body) {
		// 詳細ログは verifySlackSignature 内で出力済み
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	// 重複イベント検出（idempotency）
	// Slackはネットワーク事情で同じイベントを再送することがある
	if evt.EventID != "" {
		if eventIDCache.Has(evt.EventID) {
			logInfo("Duplicate event detected, ignoring: event_id=%s", evt.EventID)
			w.WriteHeader(http.StatusOK)
			return
		}
		eventIDCache.Add(evt.EventID)
	}

	// Slackの3秒制限対策：即座に200を返却
	w.WriteHeader(http.StatusOK)

	// event_callback の場合のみ非同期処理
	// Goroutineで処理することで、レスポンスタイムを短縮
	if evt.Type == "event_callback" {
		go handleEventCallback(context.Background(), evt.Event)
	}
}

// handleEventCallback はevent_callbackの本体を処理
// Goroutineで非同期実行されるため、パニックしても親スレッドには影響しない
func handleEventCallback(ctx context.Context, rawEvent json.RawMessage) {
	// パニックリカバリー：予期しないエラーでもサーバーが落ちないように
	defer func() {
		if r := recover(); r != nil {
			logError("Panic in handleEventCallback: %v", r)
		}
	}()

	var msg MessageEvent
	if err := json.Unmarshal(rawEvent, &msg); err != nil {
		logError("Failed to unmarshal message event: %v", err)
		return
	}

	// フィルタ1: DMのみ処理（チャンネル投稿は無視）
	if msg.ChannelType != "im" {
		return // ログなし（大量のチャンネルメッセージを避ける）
	}

	// フィルタ2: Bot自身のメッセージは無視（無限ループ防止）
	if msg.BotID != "" {
		return
	}

	// フィルタ3: 編集・削除等のサブタイプは無視
	if msg.SubType != "" {
		return
	}

	// 将来拡張：ファイルが添付されている場合の処理（現状はスキップ）
	if len(msg.Files) > 0 {
		logInfo("Files attached (%d files), skipping for now", len(msg.Files))
		// 将来的には画像認識等の処理を追加可能
		return
	}

	// メンション除去 & 正規化
	text := mentionRE.ReplaceAllString(msg.Text, "")
	normalized := normalize(text)

	logInfo("DM received from user=%s channel=%s text=%q normalized=%q", msg.User, msg.Channel, text, normalized)

	// キーワードマッチング（部分一致、最初にヒットしたもの）
	reply := findMatchingURL(normalized)

	// 返信送信（タイムアウト & リトライ付き）
	ctxWithTimeout, cancel := context.WithTimeout(ctx, slackAPITimeout*time.Duration(maxRetries+1))
	defer cancel()

	if err := postMessageWithRetry(ctxWithTimeout, msg.Channel, reply); err != nil {
		logError("Failed to post message to channel=%s: %v", msg.Channel, err)
	} else {
		logInfo("Reply sent to channel=%s", msg.Channel)
	}
}

// findMatchingURL はroutes.yamlからマッチするURLを検索
// 最初にヒットしたキーワードのURLを返す（部分一致）
func findMatchingURL(normalized string) string {
	cfgMu.RLock()
	defer cfgMu.RUnlock()

	for _, link := range cfg.Links {
		for _, kw := range link.Keywords {
			if strings.Contains(normalized, strings.ToLower(kw)) {
				// マッチした
				if link.Note != "" {
					return link.Note + "： " + link.URL
				}
				return link.URL
			}
		}
	}

	// マッチなし：ヘルプメッセージを返す
	return "🔎 そのキーワードは未登録みたい。\n例: 「スライド講習見たい」「ポスターについて教えて」「立替ってどうするっけ」「プリンタ情報くれ」"
}

// postMessageWithRetry は429エラー時にリトライ付きでメッセージを送信
func postMessageWithRetry(ctx context.Context, channel, text string) error {
	var lastErr error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			// リトライ前に待機（指数バックオフ）
			delay := baseRetryDelay * time.Duration(1<<uint(attempt-1))
			logWarn("Retrying postMessage (attempt %d/%d) after %v", attempt, maxRetries, delay)

			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return fmt.Errorf("context cancelled during retry: %w", ctx.Err())
			}
		}

		retryAfter, err := postMessage(ctx, channel, text)
		if err == nil {
			return nil // 成功
		}

		lastErr = err

		// 429 Rate Limit エラーの場合、Retry-After秒待機
		if retryAfter > 0 {
			logWarn("Rate limited, waiting %d seconds", retryAfter)
			select {
			case <-time.After(time.Duration(retryAfter) * time.Second):
			case <-ctx.Done():
				return fmt.Errorf("context cancelled during rate limit wait: %w", ctx.Err())
			}
		}
	}

	return fmt.Errorf("failed after %d attempts: %w", maxRetries+1, lastErr)
}

// postMessage はSlack chat.postMessage APIを呼び出す（単発）
// https://api.slack.com/methods/chat.postMessage
// 戻り値: retryAfter秒（429時）、エラー
func postMessage(ctx context.Context, channel, text string) (int, error) {
	payload := map[string]string{
		"channel": channel,
		"text":    text,
	}
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", slackPostMessageURL, bytes.NewBuffer(jsonPayload))
	if err != nil {
		return 0, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+botToken)

	// 専用HTTPクライアントを使用（コネクションプール、タイムアウト設定済み）
	resp, err := slackClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	// レスポンスボディを読み取り
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096)) // 最大4KB
	if err != nil {
		return 0, fmt.Errorf("failed to read response: %w", err)
	}

	// 429 Rate Limit チェック
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := 1 // デフォルト1秒
		if retryHeader := resp.Header.Get("Retry-After"); retryHeader != "" {
			if seconds, err := strconv.Atoi(retryHeader); err == nil {
				retryAfter = seconds
			}
		}
		return retryAfter, fmt.Errorf("rate limited (429): retry after %d seconds", retryAfter)
	}

	// Slack APIは200 OKでも "ok": false を返すことがある
	var apiResp SlackAPIResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		// JSONパース失敗（通常ありえない）
		return 0, fmt.Errorf("failed to parse response JSON: %w, body=%s", err, string(body))
	}

	if !apiResp.OK {
		return 0, fmt.Errorf("slack API returned ok=false: error=%s", apiResp.Error)
	}

	return 0, nil
}

// healthHandler はヘルスチェックエンドポイント
// Cloud Run等のヘルスチェックに使用
func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

// recoverMiddleware はパニックリカバリーミドルウェア
// 予期しないパニックでもサーバーが落ちないようにする
func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("[ERROR] Panic recovered: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func main() {
	logLevel = os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "INFO" // デフォルト
	}
	log.Printf("[INFO] Log level: %s", logLevel)

	botToken = os.Getenv("SLACK_BOT_TOKEN")
	signingSecret := os.Getenv("SLACK_SIGNING_SECRET")
	if botToken == "" || signingSecret == "" {
		log.Fatal("[FATAL] Environment variables SLACK_BOT_TOKEN and SLACK_SIGNING_SECRET are required")
	}

	var err error
	cfg, err = loadRoutes("routes.yaml")
	if err != nil {
		log.Fatalf("[FATAL] Failed to load routes.yaml: %v", err)
	}
	logInfo("Loaded %d link entries from routes.yaml", len(cfg.Links))

	eventIDCache = NewEventIDCache(eventIDCacheSize)

	// 定期的に期限切れエントリをクリーンアップ
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			eventIDCache.CleanExpired()
		}
	}()

	// Slack API用の専用クライアント（コネクションプール最適化 + TLS調整）
	slackClient = &http.Client{
		Timeout: slackAPITimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          maxIdleConns,
			MaxIdleConnsPerHost:   maxIdleConnsPerHost,
			IdleConnTimeout:       idleConnTimeout,
			TLSHandshakeTimeout:   tlsHandshakeTimeout,
			ExpectContinueTimeout: expectContinueTimeout,
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/events", eventsHandler)
	mux.HandleFunc("/health", healthHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      recoverMiddleware(mux), // パニックリカバリーミドルウェア適用
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
		IdleTimeout:  idleTimeout,
	}

	// シグナルチャネル（SIGTERM, SIGINT, SIGHUP を受け取る）
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// サーバーをGoroutineで起動
	go func() {
		logInfo("Server starting on port %s...", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[FATAL] Server failed: %v", err)
		}
	}()

	// シグナル待機ループ
	for {
		sig := <-sigChan

		switch sig {
		case syscall.SIGHUP:
			// SIGHUP: routes.yamlをホットリロード
			logInfo("Received SIGHUP, reloading routes.yaml...")
			if newCfg, err := loadRoutes("routes.yaml"); err != nil {
				logError("Failed to reload routes.yaml: %v", err)
			} else {
				cfgMu.Lock()
				cfg = newCfg
				cfgMu.Unlock()
				logInfo("Successfully reloaded %d link entries from routes.yaml", len(newCfg.Links))
			}

		case syscall.SIGTERM, syscall.SIGINT:
			// SIGTERM/SIGINT: グレースフルシャットダウン
			logInfo("Received signal: %v", sig)
			logInfo("Shutting down gracefully...")

			// シャットダウン処理（既存リクエストの完了を待つ）
			ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()

			if err := server.Shutdown(ctx); err != nil {
				logError("Server shutdown failed: %v", err)
			} else {
				logInfo("Server shutdown completed")
			}
			return
		}
	}
}
