# 发版流程（RELEASING）

极狐漫客的固定发版流程，以仓库实际文件和历次真实发版（v0.4.0–v0.7.0）为准。
顺序不能乱：**先同步版本号 → 跑完发布前检查单 → 推 GitHub → 核查 Docker Hub → 同步桌面源码**。

当前版本以 `internal/version/version.go` 为准（本文写作时为 0.7.0）。

---

## 1. 版本号四处同步

每次发版，同一个版本号必须同时出现在下面四处，缺一处不发：

| # | 位置 | 改什么 |
|---|------|--------|
| 1 | `internal/version/version.go` | 两处：`const Version = "X.Y.Z"` 和 `const VersionMarker = "liking-version=X.Y.Z"` |
| 2 | `CHANGELOG.md` | 在文件顶部新增 `## vX.Y.Z` 章节（见下） |
| 3 | `Makefile` | `VERSION ?= X.Y.Z` |
| 4 | `README.md` | 「升级」一节的示例版本：`liking-upgrade --release vX.Y.Z` 与 `liking-upgrade docker --release vX.Y.Z` 两处 |

注意：

- `version.go` 的两处必须一致。`VersionMarker` 必须等于 `VersionMarkerPrefix + Version`，
  文件里的 `init()` 会在启动时校验，不一致直接 panic。标记不能拆成常量拼接：
  面板靠在 Agent 二进制里搜 `liking-version=` 字节串确认版本，拼接会被编译器拆散、搜不到。
- `CHANGELOG.md` 的新章节必须先写好再发版。`scripts/release-notes.sh vX.Y.Z` 会从
  CHANGELOG 抽取该版章节用作 Release 说明，抽不到章节、或章节里 `- ` 列表项少于 3 条都会报错退出。
  发版前先跑一遍验证：`bash scripts/release-notes.sh vX.Y.Z`。
- 改完四处后全文 grep 一遍旧版本号，确认没有漏网的示例或默认值
  （`dockerhub.yml` 的 `workflow_dispatch` 默认 tag 是手填示例，不随版同步，以 `version.go` 为准）。

## 2. 发布前检查单

以下全部通过才推 GitHub：

- [ ] **前端 build**：`cd web && npm run build` 通过。
- [ ] **Go 测试**：`go test ./...`。基线：`internal/agent` 有 2 个既有失败，属正常，不拦发版——
      `TestXrayEnvDisablesSplice`、`TestPublicListenSpecsHysteria2UDP`。
      除这两个之外的任何新增失败都必须先修。除 agent 外其余包应全过。
- [ ] **web lib 测试**：`cd web && node --test src/lib/*.test.js`，基线 24/24 全过。
- [ ] **截图对照设计稿**：本地起新版服务，用真实/种子数据截关键页（至少桌面 1440 与手机 390 两档），
      逐页与设计稿对照，对照不过不发版（蓝图铁律「设计稿即真理」）。
      历次截图分别存 `screenshots-v050/`、`screenshots-v060/`、`screenshots-v070/` 等目录留档。
- [ ] **带数据库迁移的版本，额外两件事**（见 §3）：先备份数据库，并在种子/演练环境验证迁移。
- [ ] 版本号四处同步已完成（§1），`release-notes.sh` 抽取验证通过。

## 3. 带迁移的版本：先备份，先演练

迁移只加表/加列，不改旧表、不删列（蓝图铁律「迁移只加不改」）。带迁移的版本多走两步：

1. **备份数据库**：发布前备份线上 SQLite 数据库文件（即 data 目录），并标注对应版本。
   CHANGELOG 该版章节开头也要写明「升级前请先备份 data 目录」。未备份不发版。
2. **演练环境验证迁移**：在隔离目录用旧版数据库副本跑一遍新版启动迁移，确认迁移成功、
   旧数据无损、核心 API 正常；再恢复备份、重新启动、再迁移一次，确认可重复。

v0.7.0（迁移 0032，只新增 `probe_results` / `probe_rollup_hour` / `server_metrics_min` 三表）的实际演练流程，可作模板：

- 在 `/tmp/drill` 备一份旧库（0031 + 种子数据）；
- 用 v0.7.0 启动 → 迁移成功、数据无损、核心 API 正常；
- 恢复备份 → 再次启动 → 再次迁移成功。

## 4. 推 GitHub

- 用 **GitHub 连接器 push-files** 把改动文件推到仓库 `main` 分支。
- **批次里绝不能包含 `.github/workflows/*` 文件**：连接器推 workflow 文件会被 GitHub 拒绝（403）。
  workflow 文件确需改动时，单独走 **GitHub 网页上传**，不要混进 push-files 批次，
  否则整批失败、还要拆批重推。
- 推送即触发 Docker Hub 构建（触发条件见 §5），推之前确认 §2 检查单已全过。

## 5. Docker Hub 构建（dockerhub.yml）

`.github/workflows/dockerhub.yml` 的自动触发条件：

- **push 到 `main`，且本次 push 触及以下任一路径**：
  - `internal/version/version.go`
  - `.github/workflows/dockerhub.yml` 本身
- 也可 `workflow_dispatch` 手动触发，手填的 tag 必须与 `version.go` 里的版本一致，否则流水线报错退出。

流水线做的事：版本号直接从 `version.go` 的 `const Version` 读取（不另设来源）→
构建前端 → 构建 server 与 agent 的 linux/amd64 + linux/arm64 四个二进制，并逐个校验
二进制里含 `liking-version=<版本>` 标记 → buildx 双架构构建并推送
`<DockerHub 用户名>/liking:<版本>` 与 `<DockerHub 用户名>/liking:latest` 两个 tag。

## 6. 发布后核查

推送后逐项确认，缺一不可：

- [ ] **GitHub Actions**：「Docker Hub」工作流本次运行成功（绿色），无失败步骤。
- [ ] **Docker Hub digest 一致**：新版本 tag 与 `latest` 指向同一 digest。
- [ ] **双架构齐全**：该 digest 下同时有 `linux/amd64` 与 `linux/arm64` 两个架构。

v0.7.0 的核查结果示例：`0.7.0` 与 `latest` 的 digest 同为
`sha256:59966ed58066b95eee3a472c8e802dddc7c45ad7f69a6b8b4add2ebb163f1a60`（amd64+arm64）。

## 7. 桌面同步

发布核查通过后，把本次改动文件同步回 Mac 上的桌面源码副本，保持
GitHub / Docker Hub / 桌面三处一致：

- 目标目录：`/Users/jihumanke/Desktop/liking/liking-v0.4.0/`
  （文件夹名是历史遗留的旧版本号，里面放的是当前最新源码，不要按文件夹名判断版本。）
- 同步后**读回核对**该目录下的 `internal/version/version.go`，确认 `Version` 已是新版本号。
  例：v0.7.0 发布时同步 21 个文件，读回确认 `version.go = 0.7.0`。

## 8. 回滚

- **镜像回滚（常规）**：Docker Hub 保留全部历史 tag。回滚 = 把容器镜像标签从 `latest`
  改回上一版版本号 tag，重建/重启容器即可（分钟级）。二进制安装同理：
  `liking-upgrade --release v<上一版>`（Docker 安装加 `docker` 参数）。
- **数据库一般不用动**：迁移只加表/加列，回滚到旧版后新表闲置无害，旧版本照常运行，
  不需要回滚数据库。
- **极端情况**：确需整体回退数据时，用 §3 发布前备份的数据库覆盖并重启——这正是带迁移版本必须先备份的原因。
