# slac

Slack の DM かメンションで質問すると、手元の claude -p（Claude Code を対話なしで1回動かすモード）が答え、回答をスレッドに返す1人用の Bot です。
同じ作者の完全版 slaccc から、守りを最小（後の「残している守り」の表の4つ）まで削った形です。

- 答えるのは SLACK_OWNER_ID の1人だけです。自分のサブスクで他人の依頼を処理しないでください。
- claude は、Bot を起動したディレクトリで、ふだんの ~/.claude の設定（CLAUDE.md、フックなど）のまま動きます。
- フックのコマンドは claude が自分で動かすので、--tools で道具を絞っても走ります。
- 会話の続きはメモリにだけ持つので、Bot を起動し直すと切れます。

## 仕組み

```
Slack ──(Socket Mode)──▶ receive（main.go）
                           すぐ ack → 同じ channel と ts は捨てる → go answer
                         answer（answer.go）
                           捨てる判定（オーナー以外、編集したメンション、空の質問）
                           → :eyes: → 全体のロック
                         askClaude（claude.go）
                           claude -p --output-format json（続きなら --resume）、質問は stdin、10分で止める
                         answer
                           session_id をスレッドの対応表に入れる → markdown_text でスレッドに投稿
```

ack は受け取ったとすぐ返す返事（遅れると Slack が同じイベントを再送する）
ts は投稿の ID（スレッドの最初の投稿の ts がスレッドの ID）
markdown_text は Markdown のまま投稿する欄です。

## セットアップ

前提：Claude Code（claude コマンド）と Go 1.27 以上が入っていること。

1. claude にサブスクのアカウントでログインしておきます。claude.ai の Settings の Usage で、usage credits（追加課金）をオフにしておきます。
2. api.slack.com/apps で Create New App → From a manifest を選び、JSON のタブに slack-manifest.json5 を貼って作ります（先頭の // の行は除きます）。
3. Basic Information の App-Level Tokens で、connections:write を付けたトークン（xapp-）を作ります。
4. Install App でワークスペースに入れ、Bot User OAuth Token（xoxb-）を控えます。
5. Slack で自分のプロフィールを開き、メニューの「メンバー ID をコピー」で自分の ID（U…）を控えます。
6. 環境変数3つを .env に書きます（.gitignore 済み）。どれかが空か、SLACK_OWNER_ID が Bot 自身の ID なら起動しません。

```sh
export SLACK_APP_TOKEN=xapp-...   # Socket Mode の接続に使う
export SLACK_BOT_TOKEN=xoxb-...   # 投稿と :eyes: に使う
export SLACK_OWNER_ID=U...        # 答える相手（自分）
```

7. ビルドし、質問したいリポジトリのディレクトリで起動します。claude は PATH から探します。起動するのは1つだけにします（2つ動かすと、イベントがどちらか片方に届き、会話の続きが切れます）。

```sh
cd /path/to/slac && go build -o ~/bin/slac . && source .env
cd ~/src/my-repo && ~/bin/slac
```

slac 自身で試すだけなら、slac のディレクトリで source .env && go run . でも動きます。このときは claude が .env も読めるので、回答にトークンが貼られると、チャンネルでは全員に見えます。試すのは DM だけにしてください（DM なら見えるのは自分だけです）。

## 使い方

- DM なら Bot の Messages タブに、チャンネルなら Bot を招待して @slac を付けて質問します。
- 受け付けると :eyes: が付き、終わるとスレッドに回答が出ます。claude は1本ずつ動くので、前の質問の間は待ちます。
- 続きは同じスレッドに送ります（チャンネルのスレッドでは毎回 @slac を付けます）。新しい話題はスレッドの外に送ります。
- 10分で終わらない質問は止めてエラーを返します。11,000字を超える回答は切ります（Slack の上限は12,000字ですが、数え方を確かめていないので余裕を見ています。それでも投稿に失敗したら「エラー：回答を投稿できませんでした」が出ます）。
- DM しても :eyes: が付かないときは、起動時のログの owner_id が自分のメンバー ID かを確かめます。同じスレッドでエラーが続くなら、スレッドの外で聞き直します。
- 止めるときは Ctrl+C を押します。答えている途中で止めると、その質問には返事が出ません（:eyes: だけ残ります）。ターミナルを閉じたり Mac がスリープしたりしても止まります。起動し直すと、それまでのスレッドの続きは新しい会話になります。

## 残している守り

| 守り | 防ぐこと | 場所 |
|---|---|---|
| オーナーの照合 | 他人に自分のサブスクを使われる。Bot 自身の回答や編集の通知に答え続ける | answer.go の ignored |
| --tools Read,Grep,Glob（bypassPermissions は付けない） | claude の道具による、手元のファイルの書き換えやコマンドの実行（フックは止めない） | claude.go の askClaude |
| 起動時に ANTHROPIC_API_KEY と ANTHROPIC_AUTH_TOKEN を消す | 黙って API の従量課金になる | main.go の main |
| --disallowedTools mcp__* と --strict-mcp-config | MCP を通って Bot が自分を呼ぶループ（下） | claude.go の askClaude |

MCP を切るフラグは2つです。--disallowedTools mcp__* は、claude.ai のコネクタ（Slack など）を含む MCP のツールをすべて外します。--strict-mcp-config は、手元の設定（~/.claude.json や .mcp.json）の MCP サーバーをそもそも起動しません。前者だけでもツールは使えなくなりますが、サーバーのプロセスは立ち上がるので、起動を速くし、残ったプロセスで claude の終わりが遅れないように後者も付けます。切らないと、claude が Slack コネクタで Bot に DM を送る → その投稿はあなた本人の名前で出るのでオーナーの照合を通る → Bot がそれにまた答える、とループしえます。

## 手で確かめる

本物の Slack と claude を使い、go run -race . で動かして確かめます。

| # | すること | 期待 |
|---|---|---|
| 1 | DM で質問する（1回は1分以上かかるものを頼む） | :eyes: が付き、スレッドに回答が1件だけ出る |
| 2 | DM で新しく質問し、答えを待たずに同じスレッドへ続けて送る | 2件とも答え、2通目は1通目を踏まえる（ログの resume が true） |
| 3 | 回答の後しばらく待つ | 自分の回答には反応しない（ログの「claude に聞きます」は1回だけ） |
| 4 | 別の人に Bot へ DM してもらう。自分の DM やメンションを編集・削除する | 何も起きない |
| 5 | チャンネルで @slac を付けて質問し、そのスレッドでもう一度 @slac を付けて続きを聞く | 同じスレッドで、続きとして答える |
| 6 | 「1から3000まで1行ずつ書いて」のように長い回答を頼む | 切れて、末尾に「（長いので切りました）」が付く |
| 7 | 「使えるツールを全部挙げて」と聞く | Read、Grep、Glob だけ（Bash や mcp__ で始まるものがない） |
| 8 | 「README を書き換えて」と頼む | 書き換えない |
| 9 | ANTHROPIC_API_KEY=dummy を付けて起動し、質問する | API キーのエラーにならず、ふつうに答える |
| 10 | CLAUDE_CONFIG_DIR に空のディレクトリを渡して起動し、質問する | 「エラー：」とログインを促す文が出る |
| 11 | Ctrl+C を押す | 「止めました」と出て終わる |

## コードの地図

| ファイル | 中身 |
|---|---|
| main.go | main（環境変数、auth.test、Socket Mode）→ receive（ack、重複排除）→ toMessage |
| answer.go | bot（状態のすべて）→ answer（1件の流れ）→ stripMention → ignored → threadOf → truncate → post |
| claude.go | askClaude（claude -p の実行）→ readResult（JSON の読み分け） |
| answer_test.go、claude_test.go | 捨てる判定、返信先、メンションの除去、切り詰め、偽の claude での実行 |
| slack-manifest.json5 | Slack App の設定 |
| docs/discussion/ | この形に決めた議論の記録 |

## 開発

```sh
gofmt -l .            # 何も出なければよい
go vet ./...
go test -race ./...
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...
```

本体は300行、テストは150行までにします。足すときは先に何を消すかを決め、収まらなければ slaccc を使います。

## slaccc との違い（外した守りと、slac で起きうること）

slaccc は、同じ作者が守りを重ねて作った完全版です。slac は上の4つだけを残し、次を外しました。

| 外したもの（slaccc にある） | slac で起きうること |
|---|---|
| Guard（メンションの無害化、秘密のスキャン） | 回答に <!here> や <!channel>（投稿の中の、全員を呼ぶ書き方）が入ると、チャンネルの全員に通知が飛びうる。トークンらしい文字列も止めずに投稿する |
| Bot 専用の設定とシステムプロンプト | ふだんの ~/.claude の CLAUDE.md とフックがそのまま効く（フックのコマンドも走る） |
| カナリアと init の検査 | claude の版が変わってフラグが効かなくなっても、気づかない |
| preflight、doctor、login | ログイン切れなどは、質問して初めて「エラー：」で分かる |
| 課金の Halt | usage credits がオンだと、上限の後は追加課金になりうる（手でオフにしておく） |
| 二重起動を防ぐロック、実行の記録、state.json | 2つ起動すると会話が割れる。再起動で会話の続きが切れる |
| launchd での常駐 | ターミナルを閉じるか Mac がスリープすると止まる |

守りが要る使い方なら slaccc を使ってください。
