package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"
)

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


