package main

import "strings"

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


