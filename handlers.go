package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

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

// healthHandler はヘルスチェックエンドポイント
// Cloud Run等のヘルスチェックに使用
func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}


