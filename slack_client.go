package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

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


