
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

