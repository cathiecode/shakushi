# shakushi

Go 1.26 以上でビルドする Chat Completions 用 CLI。実行時は shakushi 単体で動作し、登録する外部ツールは別途用意します。

```powershell
go build -o shakushi.exe .
$env:OPENAI_BASE_URL = 'http://localhost:11434/v1'
$env:OPENAI_MODEL = 'qwen3'
.\shakushi.exe
.\shakushi.exe -c 'こんにちは'
git diff | .\shakushi.exe -c 'コミットメッセージを生成して'
.\shakushi.exe --system '日本語で簡潔に答えてください。' --tool 'read_file.exe --root "C:\My Documents"' --verbose
```

API 接続設定は JSON が環境変数より優先されます。

| JSON | 環境変数 | 用途 |
|---|---|---|
| `model` | `OPENAI_MODEL` | モデル名（いずれかで指定必須） |
| `base_url` | `OPENAI_BASE_URL` | 既定は https://api.openai.com/v1 。末尾に /chat/completions を追加 |
| `api_key` | `OPENAI_API_KEY` | Bearer 認証用のキー。空文字列で認証なし |

`api_key` を省略した場合、接続先が環境変数の URL（未設定なら既定 URL）と一致するときだけ環境変数のキーを使います。比較時は末尾のスラッシュを無視します。キーを直接書いた設定ファイルは共有やコミットを避けてください。

端末では入力ごとに会話を続けます。入力中の Ctrl+C または EOF で終了します。処理中の Ctrl+C はターンを中断します。中断やエラーで未完了のターンは履歴に残りません。ツールによる変更は取り消されません。

-c または標準入力のリダイレクトで1ターンだけ実行します。両方ある場合は指定文、空行、標準入力全文の順に連結します。回答は stdout、診断は stderr に出ます。終了コードは成功 0、実行エラー 1、設定エラー 2、ステップ上限 3、Ctrl+C 130 です。

## システムプロンプトと設定

`--system` は指定した文字列をそのまま送ります。以前の `--system system.md` は「system.md」という文字列になります。ファイルの内容を使う場合は PowerShell で `--system (Get-Content -Raw system.md)` と指定できます。コマンドラインは外部から見える場合があるため、秘密情報は含めないでください。

設定は `shakushi --config reviewer.json` のように明示した場合だけ読み込みます。例えば次のように書けます。

```json
{
  "base_url": "http://localhost:11434/v1",
  "model": "qwen3",
  "api_key": "",
  "system": "コードをレビューしてください。\n指摘には行番号を添えてください。",
  "max_steps": 20,
  "tool_timeout": 60,
  "verbose": false,
  "tools": [["read_file.exe", "--root", "C:\\My Documents"]]
}
```

各項目は省略できます。未知の項目はエラーになります。CLI の指定が優先され、`--tool` を指定すると設定のツール一覧を丸ごと置き換えます。各配列の先頭は実行ファイル、以降は固定引数です。起動時にツールが実行されるため、信頼できる設定だけを使用してください。

## read_file

付属の外部ツールをビルドし、PowerShell から単体で試せます。

```powershell
go build -o read_file.exe ./tools/read_file
.\read_file.exe --root . describe
'{"path":"README.md","offset":1,"limit":5}' | .\read_file.exe --root . call
.\shakushi.exe --tool '.\read_file.exe --root ./tools/read_file' -c 'main.go を要約して'
```

`--root` は必須です。モデルはルートからの相対パス `path` と、任意の開始行 `offset`（1 始まり）、最大行数 `limit` を指定できます。通常ファイルのみを開き、読み取り対象の行が UTF-8 として不正な場合や NUL を含む場合はエラーになります。

`--max-bytes` は行番号と改行を含む本文の上限です（既定 61440、指定範囲 1～65408）。続きがある場合は末尾に次の offset を表示します。1 行だけで上限を超える場合はエラーになります。開始行までの読み飛ばしや継続案内は上限に含みません。

既定の名前は `read_file` で、説明文も組み込みです。同じ実行ファイルを複数登録する場合は `--name` で別名を付け、必要に応じて `--description` で用途を伝えます。

```json
{
  "tools": [
    ["./read_file.exe", "--root", "./src", "--name", "read_source", "--description", "ソースコードを読む"],
    ["./read_file.exe", "--root", "./docs", "--name", "read_docs", "--description", "設計資料を読む"]
  ]
}
```

ルート内の設定ファイルや隠しファイルも読み取れます。API キーなどを置いていないディレクトリを指定してください。

## 外部ツール

--tool を複数回指定できます。空白で区切り、シングルまたはダブルクォートで囲むと空白を保持します。バックスラッシュはそのまま渡します。シェル展開は行いません。

- 起動時に固定引数の末尾に describe を追加し、stdout から次の形式の JSON を読みます。名前の重複はエラーです。
- 呼び出しごとに固定引数の末尾に call を追加し、stdin に JSON オブジェクト1行と EOF を送ります。各プロセスは逐次実行します。

```json
{"name":"read_file","description":"Read a file","parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}}
```

call の stdout と stderr は成功・失敗ともにモデルに送ります。stderr は端末にも出ます。非ゼロ終了時はエラー情報を付けます。環境変数は OPENAI_API_KEY のみ除外します。承認や隔離の機能はありません。信頼できるツールだけを登録し、権限の制限と機密情報のマスクはツール側で行ってください。

--max-steps は1ターンの API 呼び出し上限（既定20）。--tool-timeout は call の秒数（既定60、整数）。API は300秒、describe は10秒。ツール出力は stdout と stderr それぞれ64 KiBまで。describe の stdout 超過はエラーです。キャンセル対象は直接起動したプロセスで、子孫プロセスの終了は保証しません。
