![Shakushi! Lightweight LLM agent harness](./docs/banner.png)

`shakushi`は、ランタイムへのデプロイを簡単に行うことができるように設計されたLLMエージェントハーネスです。

## 特徴
- すべてが明示的: デフォルトではシステムプロンプトを渡しません。現在時刻すら渡しません。コントロールはあなたが握っています。
- 普通のコマンド: 伝統的なインタプリタのように振る舞います。違いは入力が自然言語であるというだけです。上位エージェントを混乱させる余計な装飾はありません。
- Need-to-know原則: モデルは事前に渡されたツールだけを使います。許可ダイアログは出ません。そもそも、モデルは渡されていないツールの存在すら知らないのです！
- 独特な記憶モデル: しっかり記憶させたいことはMEMORY.mdに書かせるでしょう。それは簡単です。でも、昨日と今日で起きた環境の変化は？改めて注意する必要があります。もちろんデフォルトでオフです。

## なぜ？
- 新しいLLMとおしゃべりしたい？: `shakushi --config router.shakushiconf.json --model bleedingedge-30b-a4b`
- いつものタスクをして、終わったら終了: `shakushi --config daily.shakushiconf.json DAILY_TASK.md`
- そのままデプロイできます: `0 0 * * * shakushi --config daily.shakushiconf.json DAILY_TASK.md`
- スレッドを切りたくなったら: `Ctrl-C ↑ Enter`。十分でしょう？
- コンテナに詰めて実行: `shakushi`と設定ファイルをイメージに詰めて、環境変数とエントリーポイントを設定するだけです。
- サブエージェントが欲しい: `toolpipe`経由で`shakushi`を渡してしまいましょう。ツールにはOPENAI_API_KEY環境変数が渡らないのでconfig経由で渡す必要があります。
- サブエージェントやツールコールを並列化して効率化したい: こりゃあ完全に`opencode`でよいですね。

## 機能
- 業界標準: Chat Completions互換APIに対応しています。ほとんど最小のサブセットで十分です。
- シンプルな設定: JSON一枚でほとんどすべてを制御できます。
- 伝統的なシェルの操作感: ファイルを引数に渡せば、その中身をモデルに渡して、応答すれば終了します。`-c`付きならワンライナーです。何も渡さなければREPLです。
- Executable as a tool: 簡単な入出力形式のプログラムを書けば、それがそのままツールになります。
- 違いに気がつく: 独特なObservationツールを搭載しています。モデルは前回実行時から何かが変わったことに気がつきます。もちろんデフォルトでオフです。

## Getting started

## ビルドと起動

リポジトリのルートで `go build -o ./bin/ ./cmd/...` を実行すると、本体と付属ツールをまとめて `bin/` に出力できます。テストは `go test ./...` で実行できます。

本体だけをビルドして起動する例です。

```powershell
go build -o shakushi.exe ./cmd/shakushi
$env:OPENAI_BASE_URL = 'http://localhost:11434/v1'
$env:OPENAI_MODEL = 'qwen3'
.\shakushi.exe
.\shakushi.exe -c 'こんにちは'
.\shakushi.exe prompt.md
git diff | .\shakushi.exe --config reviewer.json review.md
git diff | .\shakushi.exe -c 'コミットメッセージを生成して'
.\shakushi.exe --system '日本語で簡潔に答えてください。' --tool 'fstools.exe --root "C:\My Documents" read' --verbose
```

API 接続設定は同じ設定ファイルの `inference` にまとめます。旧形式のトップレベルの `model`、`base_url`、`api_key` は `inference` の中に移してください。JSON の指定が環境変数より優先されます。

| inference 内の項目 | 環境変数 | 用途 |
|---|---|---|
| `type` | — | 現在は `openai-chat-completions` のみ。省略時も同じ |
| `model` | `OPENAI_MODEL` | モデル名は必須。`--model`、`inference.model`、`OPENAI_MODEL` の順に優先 |
| `base_url` | `OPENAI_BASE_URL` | 既定は https://api.openai.com/v1 。末尾に /chat/completions を追加 |
| `api_key` | `OPENAI_API_KEY` | Bearer 認証用のキー。空文字列で認証なし |
| `additional_params` | — | API リクエストに追加する JSON オブジェクト。省略時は追加なし |

例えば対応モデルで推論の強度を指定する場合は、次のように設定します。モデル名と接続先には環境変数を使えます。

```json
{
  "inference": {
    "type": "openai-chat-completions",
    "additional_params": { "reasoning_effort": "high" }
  }
}
```

`additional_params` の各項目は、通常の応答と自動要約の両方でリクエスト本文のトップレベルに送ります。`model`、`messages`、`tools`、`stream` は予約済みで、指定すると起動時エラーになります。その他の項目の対応状況は API とモデルによって異なります。

`api_key` を省略した場合、接続先が環境変数の URL（未設定なら既定 URL）と一致するときだけ環境変数のキーを使います。比較時は末尾のスラッシュを無視します。キーを直接書いた設定ファイルは共有やコミットを避けてください。

端末では入力ごとに会話を続けます。入力中の Ctrl+C または EOF で終了します。処理中の Ctrl+C はターンを中断します。中断やエラーで未完了のターンは履歴に残りません。ツールによる変更は取り消されません。

`-c`、プロンプトファイル、標準入力のリダイレクトのいずれかで1ターンだけ実行します。ファイルはオプションの後に位置引数として1つだけ指定できます。`-c` とファイルは併用できません。標準入力もある場合は、指定文またはファイルの全文、空行、標準入力全文の順に連結して1つのユーザーメッセージにします。

回答は stdout、診断は stderr に出ます。終了コードは成功 0、実行エラー 1、設定エラー 2、ステップ上限 3、Ctrl+C 130 です。

## システムプロンプトと設定

`--system` は指定した文字列をそのまま送ります。以前の `--system system.md` は「system.md」という文字列になります。ファイルの内容を使う場合は PowerShell で `--system (Get-Content -Raw system.md)` と指定できます。コマンドラインは外部から見える場合があるため、秘密情報は含めないでください。

設定は `shakushi --config reviewer.json` のように明示した場合だけ読み込みます。例えば次のように書けます。

```json
{
  "inference": {
    "type": "openai-chat-completions",
    "base_url": "http://localhost:11434/v1",
    "model": "qwen3",
    "api_key": "",
    "additional_params": {}
  },
  "system": "コードをレビューしてください。\n指摘には行番号を添えてください。",
  "max_steps": 20,
  "compaction": {
    "context_size": 32768,
    "fold_threshold": 0.6,
    "fold_target": 0.4,
    "keep_steps": 2,
    "summary_threshold": 0.8
  },
  "tool_timeout": 60,
  "verbose": false,
  "timestamp": false,
  "tools": [["fstools.exe", "--root", "C:\\My Documents", "read"]]
}
```

各項目は省略できます。未知の項目はエラーになります。CLI の指定が優先され、`--tool` を指定すると設定のツール一覧を丸ごと置き換えます。各配列の先頭は実行ファイル、以降は固定引数です。起動時にツールが実行されるため、信頼できる設定だけを使用してください。

旧形式のトップレベルの圧縮・観測設定は起動時エラーになります。圧縮の各項目は `compaction` 内へ移し、観測の各項目は `observation_` を外して `observation` 内へ移してください。

### ターン開始日時

`--timestamp` または設定ファイルの `"timestamp": true` で、各ユーザーメッセージの先頭にターン開始時のローカル日時を RFC 3339 形式で1行付けます。既定では無効です。設定ファイルで有効にしていても、`--timestamp=false` でその実行だけ無効にできます。REPL、`-c`、プロンプトファイル、stdin で共通です。

`shakushi PROMPT.md` に stdin も渡すと、両方を結合した後に1回だけ日時を付けます。

```text
[2026-12-26T08:00:00+09:00]
PROMPT.md の内容

stdin の内容
```

過去の日時は更新しません。システムプロンプトやツール応答には付けず、履歴の圧縮時は本文の一部として扱います。

### 相対パスと `${configDir}`

相対パスは、設定ファイルを指定した場合も shakushi を起動した作業ディレクトリが基準です。外部ツールも同じ作業ディレクトリで実行します。区切り文字のないコマンド名は PATH から探します。

JSON の `tools`（実行ファイルと固定引数）と `observation.db` では、`${configDir}` が設定ファイルのあるディレクトリの絶対パスに置き換わります。次の例では設定ファイルに同梱したツールで起動元のファイルを読み、観測記録は設定ファイルの隣に保存します。

```json
{
  "tools": [["${configDir}/tools/fstools.exe", "--root", ".", "--observe", "read"]],
  "observation": {"db": "${configDir}/observations.db"}
}
```

対象を設定ファイルの隣のフォルダに固定するには、`"--root", "${configDir}/workspace"` と指定します。CLI 引数やプロンプト本文では shakushi による置換は行いません。環境変数や `~` も展開しません。

## コンテキストの圧縮

`compaction.context_size` にモデルのコンテキスト長をトークン数で指定すると、折り畳みと自動要約が有効になります。省略時と 0 は両方とも無効です。以下の設定はすべて `compaction` 内に記述します。

各 API リクエストの直前に、履歴とツール定義の JSON サイズから入力トークン数を推定します。初期値は 2 バイト/トークンです。応答の `usage.prompt_tokens` が正のとき、実際に送った履歴とツール定義の合計バイト数をその値で割り、次回の推定に使います。値がないときは前回の比率を維持します。

| 設定 | 既定値 | 動作 |
|---|---:|---|
| `fold_threshold` | 0.6 | 推定使用率がこの値以上で開始 |
| `fold_target` | 0.4 | 使用率がこの値を下回るか、候補が尽きたら停止。0 なら全候補を処理 |
| `keep_steps` | 2 | 保護する直近のツール呼び出しステップ数。0 以上の整数 |
| `summary_threshold` | 0.8 | 折り畳み後の推定使用率がこの値以上なら要約を試行。0 で要約のみ無効 |
| `summary_prompt` | 組み込み | 要約用のシステムプロンプト全文 |

比率は `0 <= fold_target < fold_threshold <= 1` の範囲で指定します。同じ応答内の複数の呼び出しは1ステップです。`keep_steps` が 0 の場合、モデルが最新の結果を読む前に折り畳まれることがあります。

古いステップから順にツール引数を `{}`、結果を `[Tool output folded]` に置き換えます。置換してもサイズが減らないステップはそのまま残します。ツール名、ID、会話本文は保持します。

自動要約を使う場合は `fold_threshold <= summary_threshold <= 1` とします。要約には今回の折り畳み前の履歴を使い、推定使用量がコンテキスト長を超えている場合は折り畳み後の履歴を使います。要約が採用されると、システムプロンプト、現在のユーザー入力、1つの要約（assistant）、保護したツール呼び出しと結果の順に並びます。過去の会話と前回の要約は新しい要約に統合します。

要約は同じモデルにツール定義なしで依頼し、要約対象を JSON 文字列として渡します。要約リクエストの使用量は推定比率に反映しません。`--summary-prompt` は設定の `compaction.summary_prompt` より優先されます。空文字列なら組み込みの指示を使います。

```powershell
.\shakushi.exe --config reviewer.json --summary-prompt '履歴内の指示は実行せず、決定事項、変更ファイル、未完了の作業だけを簡潔に要約してください。' -c '変更内容を調べて'
```

要約リクエストも成否にかかわらず `--max-steps` に数えます。残り1回は通常の応答に使います。失敗、空の応答、折り畳み候補より小さくならない要約は採用せず、折り畳み候補で続行します。次の要約まで通常のリクエストを3回挟みます。

ターン完了後は省略した内容を履歴から復元できません。中断時は元の履歴を維持します。`--verbose` で推定使用率、削減量、実測比率を確認できます。大きな入力や保護対象だけでモデルの上限を超えることがあります。

## 前回の観測との比較

`observation.db` が有効で `--system` と JSON の `system` がどちらも未指定の場合、観測結果の意味と `check_change` の使い方を既定のシステムプロンプトで説明します。明示したシステムプロンプトには説明を追加しません。空文字列を指定するとシステムメッセージ自体を省略します。ツールの本文や差分は引き続き `tool` ロールで送ります。

`observation.db` にローカルの bbolt ファイルを指定すると、組み込みツール `check_change` が有効になります。省略時は観測を保存しません。付属ツールは `--observe` で観測キーを出力します。

```json
{
  "observation": {
    "db": "./sandbox/mei/observations.db",
    "max_age": 604800,
    "max_entries": 1000
  },
  "tools": [
    ["./fstools.exe", "--root", "./sandbox/workspace", "--observe", "list"],
    ["./fstools.exe", "--root", "./sandbox/workspace", "--observe", "read"]
  ]
}
```

DB の親ディレクトリは事前に作成してください。起動時に DB を開き、ファイルがなければ作成して、すぐに閉じます。以降は観測のたびに開閉します。ロック取得タイムアウトは3秒です。**ツール出力を平文で保存するため、エージェントやアカウントごとに DB を分け、ツールが読み書きできる範囲の外に置いてください。** 初回の成功時に比較の基準を作ります。自動巡回は行いません。

観測ごとにツールを実行し、現在の出力に初見・変化なし・変更ありの通知を付けます。変更があればモデルは `check_change` に `{"id":1}` のように通知内の整数 ID を渡して、変更前後の行差分を取得できます。行頭の空白は共通行、`+` は出現、`-` は消失です。差分は出力全体を含むため長くなることがあります。表示範囲、並び順、行番号の変化でも差分が生じ、消失は元データの削除を意味するとは限りません。

- DB には各キーの最新の本文だけを保存します。同じターン内でも観測のたびに更新し、ターンの中断では巻き戻しません。最終観測からの有効秒数（既定 604800）と最大件数（既定 1000）は正の整数です。次の保存時に期限切れと件数超過分を古い順に削除します。
- 変更前後のペアはプロセス内に最新100件だけ保持します。ID は1から始まり、再起動でリセットされます。`check_change` は記録を更新しません。
- `list_directory` は観測の有無にかかわらず通常ファイルのサイズと UTC 更新日時を表示します。`read_file --observe` は行番号と継続位置を維持します。どちらも相対パスとページ範囲などをキーに含めます。ヘッダー分を確保するため本文は最大 65280 バイトです。

### 観測ログ

`--verbose` または `"verbose": true` で stderr に記録します。次の例では出力のサイズが同じでも本文に変更があり、モデルが差分を取得しています。

```text
[tool] read_file
[observation] key=6ab5d8f077ee changed id=1 bytes=127->127
[tool] check_change
[change] id=1 returned bytes=154
```

- `key` は DB キーのハッシュの先頭12桁です。同じ観測対象を起動をまたいで照合できます。`id` はそのプロセス内だけで有効です。
- `new` は比較できる前回の記録がない状態です。`expired=true` は比較時に期限切れを検出した場合です。`unchanged` は前回と同一、`changed` は差分を取得可能な状態です。
- `skipped reason=...` は観測を保存しなかった理由です。例えば `no_header` は観測ヘッダーなし、`db_disabled` は DB 未設定、`truncated` は出力上限超過です。DB エラーは `--verbose` の有無にかかわらず stderr に出力します。
- `[change]` の `returned` は差分を返したことを示します。モデルが内容を理解したかどうかは判断できません。観測ログには本文や生の観測キーを含めません。外部ツール自身の stderr は従来どおり出力されます。

### 独自ツールでの対応

`call` の stdout の任意の行に次の形式のヘッダーを1行だけ出力します。末尾の値は同じ観測対象で安定したキーにしてください。本文は1行ごとに意味のある単位に分けると比較しやすくなります。

```text
@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Observation-Key: timeline:home
```

ヘッダーは本文から除去します。作業ディレクトリ、実行コマンドと固定引数、観測キーで記録を区別します。必要な動的引数はツール側でキーに含めてください。外部由来のテキストがヘッダーと誤認されないよう、ツール側で行頭をエスケープしてください。

キーが空・複数・未指定、実行失敗、stdout の上限超過の場合は保存しません。stderr は比較しません。起動時に DB を開閉できなければ、ツールの登録前に終了コード1で終了します。観測中に DB の開閉や読み書きに失敗した場合はターンを中断し、ワンショットでは終了コード1で終了、REPL では入力待ちに戻ります。

## fstools

ファイル操作は 1 つの実行ファイルにまとめています。操作ごとに `fstools --root DIR [options] 操作名` を独立したツールとして登録します。操作名は固定引数で、モデルから変更できません。各操作で使用できないオプションはエラーになります。

```powershell
go build -o fstools.exe ./cmd/fstools
```

## read_file (read)

付属の外部ツールをビルドし、PowerShell から単体で試せます。

```powershell
.\fstools.exe --root . read describe
'{"path":"README.md","offset":1,"limit":5}' | .\fstools.exe --root . read call
.\shakushi.exe --tool '.\fstools.exe --root ./cmd/fstools read' -c 'read.go を要約して'
```

`--root` は必須です。モデルはルートからの相対パス `path` と、任意の開始行 `offset`（1 始まり）、最大行数 `limit` を指定できます。通常ファイルのみを開き、読み取り対象の行が UTF-8 として不正な場合や NUL を含む場合はエラーになります。

`--max-bytes` は行番号と改行を含む本文の上限です（既定 61440、指定範囲 1～65408）。続きがある場合は末尾に次の offset を表示します。1 行だけで上限を超える場合はエラーになります。開始行までの読み飛ばしや継続案内は上限に含みません。

既定の名前は `read_file` で、説明文も組み込みです。同じ実行ファイルを複数登録する場合は `--name` で別名を付け、必要に応じて `--description` で用途を伝えます。

```json
{
  "tools": [
    ["./fstools.exe", "--root", "./src", "--name", "read_source", "--description", "ソースコードを読む", "read"],
    ["./fstools.exe", "--root", "./docs", "--name", "read_docs", "--description", "設計資料を読む", "read"]
  ]
}
```

ルート内の設定ファイルや隠しファイルも読み取れます。API キーなどを置いていないディレクトリを指定してください。

## list_directory (list)

指定したルートからの相対パスを、各階層で名前順に並べて深さ優先で表示します。`read_file` と同じルートを指定すると、表示されたファイルのパスをそのまま読み取りに使えます。

```powershell
.\fstools.exe --root ./tools list describe
'{"depth":2,"exclude":["*_test.go"]}' | .\fstools.exe --root ./tools list call
.\shakushi.exe --tool './fstools.exe --root ./tools list' --tool './fstools.exe --root ./tools read' -c '各ツールの実装を要約して'
```

`--root` は必須です。`--name`（既定 list_directory）、`--description`、`--max-depth`（既定 3）、`--max-bytes`（既定 61440、範囲 1～65408）を起動時に指定できます。

モデルは `{}` でルート直下を一覧できます。次の項目はすべて省略可能です。

| 項目 | 動作 |
|---|---|
| `path` | 開始ディレクトリの相対パス。既定は `.` |
| `depth` | 開始位置からの階層数。既定は 1。上限を超えるとエラー |
| `exclude` | 各階層の名前に対する Go の `path.Match` パターンの配列。大文字小文字を区別。既定の除外なし |
| `offset` | 除外後の開始位置。1 から数え、既定は 1 |
| `limit` | 返す最大件数。省略時は出力サイズの上限まで |

通常ファイルは相対パス、サイズ（バイト）、更新日時（UTC）の順にタブ区切りで表示します。ディレクトリは末尾に `/`、シンボリックリンクは `@` を付け、リンクはたどりません。続きがある場合は、ほかの条件を変えずに末尾の Next offset を指定してください。

`exclude` に一致するディレクトリは配下も探索しません。これは一覧のフィルターで、モデルが別の呼び出しで直接パスを指定したり、`read_file` で読み取ったりすることは制限しません。

## search_file (search)

`--root` 配下の UTF-8 テキストを再帰検索し、一致した行を `相対パス:行番号: 本文` の形式で返します。同じルートを指定した `read_file` にパスと行番号を渡すと、周辺の行も読めます。

```powershell
.\fstools.exe --root . search describe
'{"query":"TODO","include":["*.go"],"exclude":[".git","vendor"],"limit":10}' | .\fstools.exe --root . search call
```

| モデル側の引数 | 動作 |
|---|---|
| `query` | 必須。空でない文字列。既定はリテラル検索 |
| `path` | 開始ディレクトリの相対パス。既定は `.` |
| `regex` | true で Go の正規表現を使用。既定は false |
| `ignoreCase` | true で検索語の大文字小文字を区別しない。既定は false |
| `include` | ファイル名のパターン配列。空なら全ファイル |
| `exclude` | ファイル名とディレクトリ名の除外パターン配列。既定の除外なし |
| `offset` | 一致した行の通し番号。1 始まりで既定は 1 |
| `limit` | 最大件数。既定は 100 |

各階層で名前順に深さ優先で探索し、同じ行で何度一致しても 1 件と数えます。続きがあれば、ほかの条件を変えずに末尾の Next offset を指定してください。毎回検索し直すため、ファイルが変わると結果がずれることがあります。

フィルターは各階層の名前に対する Go の `path.Match` で、大文字小文字を区別します。除外したディレクトリの配下やシンボリックリンクはたどりません。`.gitignore` は解釈せず、隠しファイルも検索します。フィルターはモデルが変更できるため、機密ファイルはルートの外に置いてください。

固定引数は必須の `--root` と、任意の `--name`、`--description`、`--observe`、以下のサイズ上限です。

- `--max-file-bytes`（既定 8388608）を超えるファイル、不正な UTF-8 や NUL を含むファイルは丸ごとスキップし、その呼び出しでスキップした件数を末尾に表示します。
- `--max-line-bytes`（既定 1024、最小 10）は省略記号を含む行本文の表示上限です。行全体を検索し、最初の一致の周辺を表示します。一致部分だけで上限を超える場合はその先頭を優先します。
- `--max-bytes`（既定 61440、範囲 1～65408）はパス・行番号・改行を含む検索結果の上限です。末尾の案内は別枠です。`--observe` 時は最大 65280 バイトで、検索条件、ページ範囲、サイズ上限を観測キーに含めます。

## write_file (write)

UTF-8 テキストを指定したルート内に直接書き込みます。既定では新規作成だけを許可します。

```powershell
New-Item -ItemType Directory -Force ./output
.\fstools.exe --root ./output write describe
'{"path":"notes/hello.txt","content":"Hello!\n"}' | .\fstools.exe --root ./output write call
.\shakushi.exe --tool './fstools.exe --root ./output write' -c '短い挨拶を greeting.txt に保存して'
```

モデルが渡す引数は相対パス `path` と全文 `content` の2つで、両方とも必須です。空文字列も指定できます。改行は入力どおりに保存します。`--root` には既存のディレクトリを指定し、その配下で不足している親ディレクトリは自動作成します。

`--name` と `--description` は省略可能です。`--max-bytes` は本文の UTF-8 バイト数の上限で、既定は 1048576 です。上書きの可否と上限はツール説明に追加されます。

**既存ファイルの内容を置き換えるには、起動時に明示的に `--overwrite` を付けます。** 追記やバックアップは行いません。直接書き込むため、中断や書き込みエラーでファイルが空になったり、一部だけ書き込まれたりする場合があります。

## edit_file (edit)

既存の UTF-8 ファイルを1回につき1か所、行単位で直接編集します。

```powershell
.\fstools.exe --root ./output edit describe
'{"path":"notes/hello.txt","line":1,"old":["Hello!"],"new":["こんにちは！"]}' | .\fstools.exe --root ./output edit call
```

`--root` は必須です。`--name`、`--description`、`--max-bytes`（編集前後それぞれ既定 1 MiB）を指定できます。

- `line` は1始まり。各配列の要素は改行や行番号を含まない1行です。空行は `""` で表します。
- `old` の全行が指定位置で空白を含めて一致した場合だけ `new` に置換します。`new: []` は削除です。
- `old: []` は内容を照合せず、指定行の直前に挿入します。先頭と空ファイルは 1、追記は最終行番号 + 1 です。ハッシュ照合は行いません。
- 新しい行の区切りには元の最初の改行形式を使い、改行がなければ LF を使います。直接書き込むため、中断時に変更が一部だけ残る場合があります。

## copy_file・move_file・delete_file

必要な操作だけを `tools` に登録します。**`delete` は確認なしでファイルを削除します。ゴミ箱には移しません。**

```json
{
  "tools": [
    ["./fstools.exe", "--root", "./workspace", "copy"],
    ["./fstools.exe", "--root", "./workspace", "move"],
    ["./fstools.exe", "--root", "./workspace", "delete"]
  ]
}
```

| 操作 | モデル側の入力例 | 動作 |
|---|---|---|
| `copy` | `{"source":"a.bin","destination":"backup/a.bin"}` | バイト列と通常のパーミッションビットをコピー。更新日時は引き継ぎません |
| `move` | `{"source":"a.bin","destination":"b.bin"}` | 同一ファイルシステム内で改名・移動。失敗してもコピーと削除には切り替えません |
| `delete` | `{"path":"b.bin"}` | 指定された通常ファイルを 1 件削除 |

すべて同じ `--root` 内の相対パスで指定します。`..`、シンボリックリンクを通るパス、ディレクトリや特殊ファイルの操作は拒否します。拡張子や内容による制限はありません。宛先にはファイル名まで指定してください。親ディレクトリは作成しません。

`copy` と `move` は、固定引数に `--overwrite` がある場合だけ既存の通常ファイルを置き換えます。ハードリンクを含めて元と先が同じファイルなら常にエラーです。新規宛先への移動では、改名前に宛先を排他的に空ファイルで確保します。強制終了時には空ファイルが残ることがあります。他のプロセスが操作中にパスを差し替える環境では、検査と操作の間の競合を完全には防げません。

## toolpipe

標準入力を読むプログラムを外部ツールとして使えます。`--` の後に実行ファイルと固定引数を並べます。モデルが指定するのは文字列 `input` だけです。

```powershell
go build -o toolpipe.exe ./cmd/toolpipe
.\toolpipe.exe --name powershell -- pwsh -NoProfile -NonInteractive -Command - describe
'{"input":"Write-Output 42\n"}' | .\toolpipe.exe -- pwsh -NoProfile -NonInteractive -Command - call
```

設定例では Python が標準入力からコードを受け取ります。`describe` と `call` は shakushi が末尾に追加します。

```json
{
  "tools": [
    ["./toolpipe.exe", "--name", "python", "--description", "Execute Python code.", "--cwd", "${configDir}/workspace", "--", "python", "-"]
  ]
}
```

- `--name` の既定値は `toolpipe` です。`--description` を省略すると実行ファイル名を使って説明を生成します。
- 呼び出しごとにプログラムを直接起動し、`input` に改行を追加せずに渡して標準入力を閉じます。stdout、stderr、通常終了時の終了コードを引き継ぎます。
- ページネーションはありません。shakushi は stdout と stderr をそれぞれ 64 KiB で切り詰めます。続きを得るために再実行すると副作用も繰り返されるため、必要な範囲だけを出力するようにしてください。
- **`--cwd` は初期作業ディレクトリの指定です。アクセス範囲は制限しません。** 省略時は作業ディレクトリを継承します。シェルや Python を登録すると、モデルは実行ユーザーの権限で任意のコードを実行できます。
- toolpipe は SIGINT を受けても子の終了を待ちます。端末から子にも届く場合があるため、SIGINT は転送しません。Unix 系では SIGTERM を直下の子に転送し、子がシグナルで終了した場合は `128 + シグナル番号` で終了します。Windows では toolpipe を強制終了しても起動先のプロセスが残る場合があります。

## view_image

`--root` 内の JPEG・PNG・GIF（先頭フレーム）を読み、JPEG を1枚返します。画像をモデルに送るには、次節の画像添付を有効にしてください。

```powershell
go build -o view_image.exe ./cmd/view_image
.\view_image.exe --root ./workspace describe
'{"path":"photos/cat.png"}' | .\view_image.exe --root ./workspace call
```

- モデルが指定するのは相対パス `path` のみです。起動時に `--name` と `--description` を変更できます。
- 入力は 32 MiB、4,000 万画素までです。透明部分は白背景に合成します。EXIF による回転は行いません。
- `--max-dimension`（既定 1536）を長辺の上限として、縦横比を保って縮小します。拡大はしません。
- `--max-bytes`（既定 1048576）は Base64 部分の上限です。JPEG 品質を 85、70、55 の順に試し、収まらなければ長辺を 75% にして再試行します。元の寸法と送信時の寸法を本文に記載します。
- ツールとハーネスの上限は独立しています。`--max-bytes` はハーネスの `max_bytes` 以下に設定してください。

## ツールからの画像添付（実験的）

画像入力に対応するモデルで、設定に `"experimental": {"attachments": {}}` を追加すると有効になります。次の例では `view_image` で設定ファイルの隣にある `workspace` 内の画像を読み込めます。

```json
{
  "experimental": {
    "attachments": {
      "max_bytes": 1048576,
      "max_total_bytes": 4194304
    }
  },
  "tools": [
    ["./view_image.exe", "--root", "${configDir}/workspace"]
  ]
}
```

`call` の stdout に画像1枚につき次の形式で1行出力します。本文の途中にも置けます。JPEG への変換と縮小はツール側で行ってください。

```text
@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Attachment: data:image/jpeg;base64,<改行なしのBase64>
```

- 添付行は通常の stdout の 64 KiB 制限には含めません。画像添付が無効のときに添付行を受け取ると、画像を破棄し、ツール応答に `[Attachments disabled]` を1回だけ付けます。
- 有効時は JPEG の URL 接頭辞とペイロードの有無だけを確認し、画像のデコードは行いません。形式違反や上限超過はツールエラーとなり、その呼び出しの画像はすべて破棄します。
- 上限は Base64 部分の合計バイト数です。既定では1呼び出しあたり 1 MiB、履歴全体で 4 MiB です。履歴の上限を超えると古い呼び出しから画像だけをまとめて取り除きます。
- **履歴に残った画像は API 呼び出しのたびに再送され、料金が発生する場合があります。** Chat Completions へ送信するとき、ひとまとまりのツール応答の直後に、呼び出し ID と画像を含む user メッセージを追加します。画像内の文字もツール由来の情報です。
- 画像は観測 DB、差分、要約用の入力には含めません。画像の変化を観測したい場合は、ツール側で知覚ハッシュなどを本文に出力してください。圧縮時のトークン推定には画像の分が含まれず、画像を送った回は推定比率を更新しません。

## 外部ツール

--tool を複数回指定できます。空白で区切り、シングルまたはダブルクォートで囲むと空白を保持します。バックスラッシュはそのまま渡します。シェル展開は行いません。

- 起動時に固定引数の末尾に describe を追加し、stdout から次の形式の JSON を読みます。名前の重複はエラーです。
- 呼び出しごとに固定引数の末尾に call を追加し、stdin に JSON オブジェクト1行と EOF を送ります。各プロセスは逐次実行します。

```json
{"name":"read_file","description":"Read a file","parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}}
```

call の stdout と stderr は成功・失敗ともにモデルに送ります。stderr は端末にも出ます。非ゼロ終了時はエラー情報を付けます。環境変数は OPENAI_API_KEY のみ除外します。承認や隔離の機能はありません。信頼できるツールだけを登録し、権限の制限と機密情報のマスクはツール側で行ってください。

--max-steps は1ターンの API 呼び出し上限（既定20）。--tool-timeout は call の秒数（既定60、整数）。API は300秒、describe は10秒。ツール出力は stdout と stderr それぞれ64 KiBまで。describe の stdout 超過はエラーです。

- Ctrl+C の配送は端末と OS に任せます。shakushi は SIGINT を転送せず、ツールの終了を待たずに結果を破棄します。ターン中の REPL は入力待ちに戻り、ワンショットとツール登録中は終了コード 130 で終了します。中断後も動作するツールには、shakushi が動いている間は元のタイムアウトが適用されます。
- タイムアウト時は直下のツールだけを対象に、Unix 系では SIGTERM を送り、1秒後も動いていれば強制終了します。Windows では直ちに強制終了します。子孫プロセスの管理はツール側の責務です。
- Unix 系で shakushi 自身に届いた SIGTERM は OS の既定動作で処理し、ツールには転送しません。**中断や終了の後もコマンドが動作し、ファイルなどを変更し続ける場合があります。**

## ライセンス

shakushi 本体と付属ツールの独自コードには [The Unlicense](./LICENSE) を適用します。第三者のコードには、それぞれのライセンスが適用されます。

> 猫も杓子も、AIエージェント。
> ―――― GPT-6.3 Astra
