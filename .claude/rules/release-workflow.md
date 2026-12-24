---
paths:
  - ".github/workflows/**"
---

# リリースワークフロー

## 全体の流れ

リリースは [tagpr](https://github.com/Songmu/tagpr) によって自動化されている。

```
[main] PR がマージされる
  → tagpr.yml が tagpr-from-v* ブランチを force-push で作成・更新
  → [tagpr-from-v*] build-release.yml が Docker image をビルド・attest し、ビルドしたコミットの上に
     action.yml の digest だけを変えるコミット（pin commit）を足す
  → [PR: tagpr-from-v* → main] verify-action.yml が、head が pin commit であることと、
     image がその親コミットからビルドされたことを検証
  → PR をマージ
  → [main] tagpr がマージコミットに vX.Y.Z タグを打つ
  → [tag: vX.Y.Z] release.yml が image の来歴を検証して、image のタグ付けと GitHub Release の作成を行う
```

## ワークフローファイル一覧

| ファイル | トリガー | 役割 |
|---------|---------|------|
| `tagpr.yml` | `main` へのプッシュ | リリース PR の作成・更新、マージ後のタグ付け |
| `build-release.yml` | `tagpr-from-*` へのプッシュ | Docker image をビルド・attest し、digest を action.yml に書き込む pin commit を足す |
| `verify-action.yml` | `main` への PR（`pull_request_target`） | `action.yml` の `runs` が変わっていないこと。リリース PR では image とソースの対応 |
| `release.yml` | タグ `v*.*.*` のプッシュ | image の来歴の検証、image のタグ付け、メジャーバージョンタグのプッシュ、GitHub Release の作成 |

## image とソースを対応させる

利用者が実行するのは `action.yml` の `runs.image`（digest 指定）の image で、レビューやタグの対象はリポジトリのソース。この 2 つが食い違わないよう、次の 3 か所で同じ関係を保つ。

**関係: 「image をビルドしたコミット」と「その image を指すコミット」の違いは、`action.yml` の image の行だけ。**

1. `build-release.yml` は、pin commit を `$GITHUB_SHA`（ビルドしたコミット）を親にして作り、ブランチは force なしで進める。ビルド中に tagpr が force-push し直していたら更新は拒否され、何も pin しない（新しい push の run が自分の image を pin する）。ブランチの先頭に Contents API でコミットを足す方式にしてはいけない。ビルドしていないコミットの上に、別のコミットの image が pin される。
2. `verify-action.yml` は、リリース PR の head が「親が 1 つで、親との違いが `action.yml` の image の行だけ」のコミットであることを確かめ、attestation が示すビルド元のコミット（`--source-digest`）が、その親であることを確かめる。attestation だけでは「このブランチのどこかのコミットからビルドされた」ことしか分からず、古い push の image が通ってしまう。
3. `release.yml` は、タグが指すコミットと、attestation が示すビルド元のコミットの違いが、`action.yml` の image の行だけであることを確かめる。リリース PR を、main が進んだあとにマージすると、マージコミットにはビルドに入っていない変更が含まれる。そのときは image のタグ付けも Release の作成もせずに失敗する。

tagpr は、ブランチを作り直すときに、前のブランチにあった pin commit を cherry-pick して持ち越す。持ち越された pin commit が指すのは古いコミットの image なので、2 の検証で落ちる（head がそのコミットのままになることは通常ない。あとに `[tagpr] update CHANGELOG.md` と新しい pin commit が続く）。

`verify-action.yml` は `pull_request_target` で動く。**PR の内容を checkout したり実行したりしてはいけない。** コミット・ツリー・`action.yml` は API で読んで比べるだけにする。PR が書いた文字列をログに出すと、ワークフローコマンド（`::set-output` や `##[...]`）として解釈されうるので、検証に使う値をステップの output で受け渡さない。

## build-release の無限ループ防止

build-release は pin commit を push するため、それ自体が push イベントをトリガーする。job-level の `if` 条件で無限ループを防いでいる：

```yaml
if: "github.event.forced || !startsWith(github.event.head_commit.message, 'chore: pin Docker image digest')"
```

- `github.event.forced == true` → tagpr の force-push → **実行**（新しいコードが入ったので再ビルドが必要。先頭が持ち越された pin commit でも実行する）
- `github.event.forced == false` かつメッセージが `chore: pin Docker image digest` → build-release 自身のコミット → **スキップ**

pin commit のメッセージを変えるときは、この条件も一緒に変える。

注意：Docker image の digest はビルドのたびにタイムスタンプで変わるため、digest の比較による冪等チェックは機能しない。

## build-release の concurrency

`concurrency` は `cancel-in-progress: false` で、同じグループで待てる run は 1 つだけ。あとから来た run が、待っている run を置き換えてキャンセルする。キャンセルされるのは、古くなった先頭の run か、スキップされる pin commit の run だけになる（pin commit が、ビルドしたコミットの上にしか乗らないため）。

## build-release がトークン取得に使う image

`build-release.yml` の "Create GitHub App Token" ステップは `uses: ./` でワークスペースの `action.yml` を参照する。その前のステップで `action.yml` の digest を書き換えているので、**ここで動くのは、いまビルドしたばかりの新しい image**。トークンを発行できない image は pin されない（スモークテストを兼ねている）。

Google Cloud の認証（`google-github-actions/auth`）は、image のビルド・push・attest のあとに置く。このステップはワークスペースに credentials ファイルを書き、ワークスペースは image のビルドコンテキストになる。`.dockerignore` も、ビルドに要るもの（`go.mod` / `go.sum` / `cmd/` / `internal/` / `pkg/`）だけを通す allowlist にしてある。

## image の中身を調べる方法

digest からソースコミットを特定するには、attestation を見る：

```bash
gh attestation verify oci://ghcr.io/yagihash/ghat@sha256:<digest> --repo yagihash/ghat \
  --format json --jq '.[].verificationResult.signature.certificate | {sourceRepositoryDigest, sourceRepositoryRef}'
```

- `sourceRepositoryDigest` がビルド時の `tagpr-from-*` ブランチのコミット（pin commit の親）
- `git log --oneline <sha> --first-parent` で含まれる main コミットを確認できる

## main ブランチの Required status checks

ruleset は `yagihash/.github` の `repos/repositoryset.yaml` で管理している。ruleset "Required checks" が必須にしているのは次の 2 つ：

| コンテキスト名 | ワークフロー | 役割 |
|--------------|------------|------|
| `ci-ok` | `ci.yml` | `check-actions-security`（ghalint + arbitre）と `test`（gofmt、go vet、go test、docker build）の集約 |
| `verify-action` | `verify-action.yml` | `action.yml` の `runs` の検証 |

`ci.yml` にジョブを足したら、`ci-ok` の `needs` にも足す。

### paths フィルタの注意事項

trigger レベルの `paths` / `paths-ignore` は使わないこと。パスが一致しないときワークフロー自体が起動せず、required check が PR に現れなくなりマージ不可になる。

paths フィルタが必要な場合は `dorny/paths-filter` を `changes` ジョブで使い、後続ジョブを `if` 条件で skip する方式を使う。GitHub は `if` で skip されたジョブを "Skipped"（＝ passing）として扱い、required check の要件を満たす。
