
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

### セッションでファイルを再利用する

`POST /sessions` が発行した `session_id` を指定すると、複数の `POST /run` で同じサンドボックスを使えます。次の例では最初のリクエストで CSV を一度だけ転送します。ポートフォワードを起動した状態で実行してください。

```bash
base=http://localhost:8080
sid=$(curl -fsS -X POST "$base/sessions" | python3 -c 'import json,sys; print(json.load(sys.stdin)["session_id"])')
printf 'value\n12\n30\n' > input.csv
curl -fsS "$base/run" -F "session_id=$sid" -F 'files=@input.csv' \
  -F 'prompt=Pythonで /tmp/data/input.csv のvalue列を合計し、/tmp/total.txt に保存して'
curl -fsS "$base/run" -H 'Content-Type: application/json' \
  -d "{\"session_id\":\"$sid\",\"prompt\":\"Pythonで /tmp/total.txt を読み、元のCSVと照合して\"}"
curl -fsS -X DELETE "$base/sessions/$sid"
```

- `session_id` を省略すると、そのリクエスト内の全ツール呼び出しで同じ環境を使い、応答後に破棄します。Python は毎回別プロセスで、会話履歴や変数は引き継ぎません。コードは `python3 -c` に渡し、1 回 131,071 バイトまでです。
- 複数ファイルは `-F 'files=@...'` を繰り返します。ファイルは `/tmp/data/<ファイル名>` に配置され、モデルには名前とサイズ、ツールの実行結果が渡ります。アップロード後にモデル呼び出しが失敗した場合、同一セッションでファイルを再送せずに処理を再試行できます。
- 転送上限は 1 リクエスト 32 ファイル、合計 100 MiB（`MAX_UPLOAD_MIB`）、セッション累計 128 ファイル、合計はリクエスト上限の 5 倍です。上限超過は容量が HTTP 413、リクエストのファイル数や不正な名前が 400、セッション内の同名ファイルは 409 です。転送中はエージェントの一時ディスクにファイル合計分の空きが必要です。
- セッション ID を持つクライアントはファイルを操作できます。処理は同一セッションごとに直列化し、処理終了後 30 分の無操作または明示的な削除で破棄します。エージェントは 1 レプリカで対応表をメモリに保持するため、再起動するとセッションは失効します。未登録・失効時は HTTP 410 です。残存環境は OpenSandbox の TTL で回収します。
- kind では `deploy/agent-pool.yaml` の Pool に 1 台待機させ、最大 3 台まで割り当てます。新規取得に失敗すると通常起動に切り替えます。`SANDBOX_POOL` を空にすると常に通常起動します。既存クラスタでは手順 2 と 5 を再実行して Pool の取得待ち設定とマニフェストを反映してください。
- 1 エージェントあたりセッションは最大 128 件です。multipart の一時保存からサンドボックスへの転送完了までは最大 4 件を同時に処理します。どちらも満杯の場合は HTTP 429 を返します。既定の一時ディスク使用量は合計最大 400 MiB 分のファイルデータです。
- `SANDBOX_IMAGE` に既定と異なるイメージを指定した場合は、そのイメージで直接起動します。
