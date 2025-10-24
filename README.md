# labbot — Slack DM Bot (Events API)

DM のキーワードに反応し、`routes.yaml` に定義した URL を返信する Slack ボットです。HTTP ベース（Events API）で、Cloud Run 等にデプロイできます。

---

## 必要要件

- Go 1.22+
- Docker（任意：コンテナ実行/ビルド）
- Google Cloud SDK（任意：Cloud Run デプロイ）
- Slack App（Bot Token, Signing Secret）

---

## 環境変数

| 変数名                 | 説明                             |
| ---------------------- | -------------------------------- |
| `SLACK_BOT_TOKEN`      | Bot User OAuth Token             |
| `SLACK_SIGNING_SECRET` | リクエスト署名検証用シークレット |
| `PORT`                 | HTTP ポート（既定: 8080）        |

セキュリティ: 機密値は Git にコミットしないでください。`.env` や Secret Manager を利用してください。

---

## セットアップ（routes.yaml）

このリポジトリにはサンプル `routes.example.yaml` を同梱しています。使用前に `routes.yaml` を作成してください。

```bash
cp routes.example.yaml routes.yaml
# 中身を環境に合わせて編集
```

`routes.yaml` フォーマット例:

```yaml
links:
  - keywords: ["example", "サンプル"]
    url: "https://example.com"
    note: "説明テキスト"
```

---

## 実行方法（ローカル）

```bash
export SLACK_BOT_TOKEN='xoxb-...'
export SLACK_SIGNING_SECRET='abc123...'
PORT=8080 go run .
```

URL Verification の簡易テスト:

```bash
curl -X POST http://localhost:8080/events \
  -H "Content-Type: application/json" \
  -d '{"type":"url_verification","challenge":"test"}'
# => test
```

---

## 実行方法（Docker）

```bash
docker build -t labbot:latest .
docker run --rm -p 8080:8080 \
  -e SLACK_BOT_TOKEN='xoxb-...' \
  -e SLACK_SIGNING_SECRET='abc123...' \
  -v "$(pwd)/routes.yaml:/routes.yaml:ro" \
  labbot:latest
```

補足（volume のマウント先について）:

- 本リポジトリの Dockerfile は `WORKDIR /` のため、上記のようにコンテナ内 `/routes.yaml` へマウントすれば動作します。
- もし `WORKDIR /app` の Dockerfile を使う場合は、次のように `/app/routes.yaml` にマウントしてください。

```bash
docker run --rm -p 8080:8080 \
  -e SLACK_BOT_TOKEN='xoxb-...' \
  -e SLACK_SIGNING_SECRET='abc123...' \
  -v "$(pwd)/routes.yaml:/app/routes.yaml:ro" \
  labbot:latest
```

---

## デプロイ（Google Cloud Run）

```bash
gcloud builds submit --tag gcr.io/<PROJECT_ID>/labbot:latest
gcloud run deploy labbot \
  --image gcr.io/<PROJECT_ID>/labbot:latest \
  --region <REGION> \
  --allow-unauthenticated \
  --set-env-vars SLACK_BOT_TOKEN='xoxb-...' \
  --set-env-vars SLACK_SIGNING_SECRET='abc123...'
```

Secret Manager を使う場合（例）:

```bash
gcloud run deploy labbot \
  --image gcr.io/<PROJECT_ID>/labbot:latest \
  --region <REGION> \
  --allow-unauthenticated \
  --update-secrets SLACK_BOT_TOKEN=slack-bot-token:latest \
  --update-secrets SLACK_SIGNING_SECRET=slack-signing-secret:latest
```

---

## Slack App 設定（要点）

1. OAuth & Permissions
   - Bot Token Scopes: `chat:write`, `im:history`
   - 変更後に「Reinstall to Workspace」を実施
2. Event Subscriptions
   - Enable: ON
   - Request URL: `https://<Service URL>/events`
   - Subscribe to bot events: `message.im`

重要メモ:

```text
Bot Token Scopes: chat:write, im:history
変更後は必ず「Reinstall to Workspace」を押して反映してください。
```

---

## トラブルシューティング（要点）

- Verified にならない: `SLACK_SIGNING_SECRET` と公開 URL を確認
- 返信がない: `message.im` を購読しているか、Scopes を確認
- `invalid signature`: サーバー時刻・シークレットの不一致を確認

---

## プロジェクト構成（要点）

```
labbot/
├── main.go
├── routes.example.yaml
├── go.mod / go.sum
├── Dockerfile
└── README.md
```

`routes.yaml` は機密/環境依存のためリポジトリへコミットしないでください（`.gitignore` 推奨）。

---

## ライセンス

MIT License
