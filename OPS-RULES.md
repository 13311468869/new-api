# 运维与发布规矩（OPS-RULES）

本文件适用于本仓库（new-api 定制版）的所有开发与上线操作，包括由 AI 助手执行的部分。
动手前先读完本文件；文件与口头指令冲突时，以「更保守的一方」为准。

制定的直接原因：2026-12-18 连续发生两起事故。

1. 用一份缺模块的二进制替换 aitoken 线上版本，导致「官方 Key 管理」页面消失，且该模块源码只存在个人电脑上、仓库里没有留存，无法复原。
2. 用户只是「在方案列表里选了第 3 条」，执行方当成发布许可，直接动了生产环境。

这两条分别对应下面的第 3 节（上线前自检）和第 1 节（授权口径）。

---

## 1. 授权口径：只认两个动词

| 动词 | 含义 | 允许做什么 | 不允许做什么 |
| --- | --- | --- | --- |
| **改** | 改代码/改配置/本地验证 | 改仓库代码、跑单测、`go build`、本地起服务验证、commit、push | 登录生产机、改 `.env`、重启容器、改 nginx、构建生产镜像 |
| **发** | 上线 | 第 3 节全部流程 | 跳过任何一项自检 |

判定规则：

- 用户说「选第 N 条」「就这个方案」「开始吧」「写代码」「先本地测」「搬密钥」→ 一律是 **改**，不是 **发**。
- 只有出现「发」「上线」「更新到线上」「发布」「推到生产」等明确字样，才算 **发**。
- 拿不准就停手问一句。**问一句的代价远小于上线一次的代价。**
- 用户否决过某个操作后，不得换一种写法重试，也不得拆成多步绕过。

---

## 2. 完成定义

「改」的完成不是本地 commit，而是：

```
git rev-parse HEAD == git rev-parse origin/dev
```

- 本地 commit 未 push **不算完成**，汇报时必须写「未完成，未 push」。
- 禁止只把改动留在本地目录、临时目录、`/tmp`、个人电脑桌面。
- 禁止 `git push --force`。
- 每处改动单独 commit，commit message 写清「改了什么、为什么」。
- 定制功能（非上游原生的页面、路由、表）必须在仓库里能找到源码文件；仓库里找不到的实现，视为**不可发布**。

---

## 3. 上线前五项自检（缺一项就停）

上线前把下面这张表填好、原样打印给用户，用户回「继续」才动手。

```
源码   commit=<sha>            远端同步=<yes/no>
二进制 MD5=<md5>               vcs.revision=<sha>   dirty=<no>
基线   scripts/check-customization.sh = <27/27>
备份   库(排除 logs)/.env/nginx = <路径>
回滚   上一版镜像 tag = <tag>
```

每一项的取证方式：

- **源码**：`git rev-parse HEAD` 与 `git rev-parse origin/dev` 必须相同；`go version -m <binary> | grep vcs` 里的 revision 必须等于该 commit，且不能带 `+dirty`。
- **二进制**：`md5sum <binary>` 与上传到目标机后 `md5sum` 结果必须一致；文件大小一并记录。
- **基线**：`bash scripts/check-customization.sh <binary>` 必须 27 条硬指标全绿。硬指标清单见 `scripts/feature-baseline.txt`，页面文案见 `scripts/feature-baseline-soft.txt`。少一条就停，不许「先上线再补」。
- **备份**：数据库（`--ignore-table` 排除 `logs`）、两个实例的 `.env`、nginx 配置，三者齐全才允许动生产。
- **回滚**：确认上一版镜像 tag 仍在本机 `docker images` 里，且知道怎么切回去。

任何一项拿不出证据，结论是「不能上线」，不是「应该问题不大」。

---

## 4. 每次任务开头和结尾各写两行

开头：

```
本次范围：只做 <X>，不做 <Y>，不碰生产。
```

结尾：

```
本次未做：<明确列出没做的事，例如「未改 .env」「未重启容器」「未碰 nginx」>
```

目的是让用户一眼能看出有没有越界。任何「顺手也把……做了」，先问。

---

## 5. 生产环境红线

### 5.1 入口

- 所有 SSH 一律从**本机 Windows 直连**目标机，密钥 `C:\Users\Administrator\.ssh\newapi_deploy`。
- 云主机（39.96.159.242）出口 IP 被目标机 22 端口拦截，**不得当跳板**。
- 频繁连接会被拒，两次尝试间隔 60–120 秒。
- Windows ssh 必须带 `-o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=no`。

### 5.2 容器

- 实例目录：`/www/dk_project/dk_app/newapi/newapi_YKwy`（3000，公网）、`newapi_YKwy2`（3001，备用），共用 mysql / redis。
- **只能** `docker compose up -d --no-deps new-api` 或 `docker compose stop -t 30 new-api`（必须带服务名 `new-api`）。不带服务名会连带停掉 mysql/redis，曾因此出现过一次 500。
- 实例的 `.env` 中 `VERSION` 决定镜像 tag，格式为 `custom8userNN-v-97ee85cc8`，**不是** `v-97ee85cc8-custom8-userNN`。写错会去 Docker Hub 拉一个不存在的镜像并报 `not found`。
- 页面对外显示的版本号由容器环境变量 `VERSION` 控制，固定为 `v-97ee85cc8-custom8`，内部 `userNN` 只出现在镜像 tag 里，不要改对外显示值。

### 5.3 nginx

- 443 是独立实例，配置文件 `/etc/nginx-https/https.conf`。
- 必须 `nginx -t -c /etc/nginx-https/https.conf` 校验，`nginx -c /etc/nginx-https/https.conf -s reload` 重载。裸 `reload` 会打到宝塔的 80。
- 摘实例先加 `down`，改完再 `diff` 与切换前的配置，必须完全一致（SAME）。

### 5.4 排空判据

被替换实例的「非 `/api/status` 的 `/api/` 请求 = 0，持续 75–90 秒」才允许 recreate。不能用「看起来没流量了」代替。

---

## 6. 上线流程（顺序固定，不得调换）

1. **备份**：数据库（排除 `logs`）+ 两个实例 `.env` + nginx 配置，落到 `/root/backup_<日期>_<版本>/`，并记录上线前关键表行数。
2. **金丝雀**：先升备用实例（3001），确认 `healthy`、`/api/status` 连续 5 次 200、关键自定义接口返回预期状态码（存在且有鉴权保护，例如 401 而不是 404）。
3. **摘流**：nginx 里给待换实例（3000）加 `down` → `nginx -t` → reload。
4. **排空**：按 5.4 判据观察，达标才继续。
5. **重建**：`docker compose up -d --no-deps new-api`（带服务名）。
6. **恢复**：去掉 `down` → `nginx -t` → reload → 与切换前配置 `diff`，必须 SAME。
7. **验收**：公网 `/api/status` ≥10 次全 200；主要页面 `/`、`/bailian`、`/log`、`/channel-margin` 全 200；`access.log` 最近窗口内 5xx = 0；上线前后表行数一致；两实例 `healthy`。
8. **留档**：把 commit、构建命令、二进制 MD5、镜像 tag、备份路径、验收数据写进 `/home/user/release-log.md`。

---

## 7. 镜像与二进制

- 构建目录：`/root/newapi-build/`，`Dockerfile.custom` 从 `${BASE_IMAGE}` 起，`COPY new-api-linux-amd64 /new-api`。
- 二进制文件名必须是 `new-api-linux-amd64`（Dockerfile 里写死），换新版本前先备份当前文件为 `new-api-linux-amd64.prev-<旧tag>`。
- `BASE_IMAGE` 用上一版的完整 tag，**不要用 `latest`**，否则构建时刻不同会得到不同运行时。
- 二进制来源必须是「干净的 commit 编译产物」，不允许拿别人给的、来源不明的二进制替换线上。
  - 编译命令：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o <out> .`
  - 前端是 `go:embed web/dist`，**任何前端改动都必须重编二进制**，只换静态文件无效。

---

## 8. 定制功能基线（防「功能悄悄少一块」）

线上二进制里必须存在的项目记录在两个清单里：

- `scripts/feature-baseline.txt`：27 条硬指标（页面名、API 路径、表名）。
- `scripts/feature-baseline-soft.txt`：页面文案软指标。

校验脚本：

```
bash scripts/check-customization.sh <二进制路径>
```

三段检查：源码文件是否存在、路由是否注册、二进制里是否含相应字符串。任一缺失 `exit 1`。

**维护约定**：新增任何定制页面/路由/表，必须在同一个 commit 里往清单加一条。清单没加，等于下次上线注定丢。

---

## 9. 发现越界时怎么办

已发生的越界，不隐瞒、不「补一句就过」：

1. 立即停手，说明已改动了什么（哪台机、哪个文件、有没有重启过容器）。
2. 给出回滚动作与所需时间。
3. 等用户指示，不自行回滚（回滚也是生产变更）。
4. 事后在本文件或 `release-log.md` 里补一条事故记录。

---

## 10. 事故档案

| 日期 | 事故 | 根因 | 之后的护栏 |
| --- | --- | --- | --- |
| 2026-12-18 | 换二进制后「官方 Key 管理」页面消失，源码无留存 | 定制代码只在个人电脑上、仓库无对应源码；上线前只验证「能启动」，没验证「功能等价」 | 第 3 节基线自检 + 第 8 节清单 + 第 2 节「仓库里找不到源码的实现不可发布」 |
| 2026-12-18 | 未获发布指令即更新 aitoken 节点 | 把「用户选了方案第 N 条」当作发布许可 | 第 1 节授权口径 + 第 3 节五项自检需用户回「继续」 |

以后每出一次事，都在上表加一行。这张表比任何总结都管用。
