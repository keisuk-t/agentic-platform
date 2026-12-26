
# agentic platform

kubernetes上にAIエージェントを安全に実行するプラットフォームを構築する

- セキュアな実行環境
- リソース制御
- ロギングと監視
- アクセス制御

## システム構成

- kubernetes
- opensandbox（エージェント実行環境）

## phase1のゴール

- kindでkubernetesクラスタを構築する
- opensandboxをインストールする
- テスト用のエージェントをgolangで用意。python3のコードを実行するtoolを提供する
- エージェントにリクエストし、python3のコードを実行する

## メモ

- テスト環境をkindで構築
- テスト用のエージェントをgolangで用意。python3のコードを実行するtoolを提供する
- opensandboxを利用し、python3のコードを実行するコンテナをエージェントとは別途起動する
- エージェントはopensandboxと通信してpython3のコードを実行する
- opneaiのモデルをoauthトークンで利用する

## phase1のセットアップと使い方

```bash
# 1. kindクラスタ構築
hack/kind-up.sh

# 2. opensandboxインストール (release-1.3.1, helm umbrella chart)
hack/install-opensandbox.sh

# 3. python3+execdのsandboxイメージをビルドしてkindにロード
hack/build-sandbox-image.sh

# 4. Codex OAuthトークンをSecret登録 (~/.codex/auth.json から)
#    ※ access tokenは短命のため期限切れ時は再実行してrollout restart
hack/setup-secrets.sh

# 5. エージェントをビルド・デプロイ
hack/deploy-agent.sh

# 6. リクエスト送信
kubectl port-forward svc/agent 8080:8080
curl -X POST localhost:8080/run -H 'Content-Type: application/json' \
  -d '{"prompt": "1から10までの和を計算するpythonコードを実行して"}'
```

### 構成

- `agent/`: Goエージェント (HTTPサーバ)。`POST /run` でプロンプトを受け、ChatGPT Codex OAuthトークンで `chatgpt.com/backend-api/codex/responses` を呼び、`run_python` ツール経由でopensandboxのsandbox内でpython3を実行する
- `sandbox/`: sandboxイメージ (`python:3.13-slim` + opensandbox `execd` バイナリ)
- `deploy/`: エージェントのk8sマニフェストとopensandbox helm values
- `hack/`: セットアップスクリプト
- `.tools/opensandbox`: opensandboxリポジトリのclone先 (gitignore済み)

