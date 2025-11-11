package main

import "encoding/json"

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


