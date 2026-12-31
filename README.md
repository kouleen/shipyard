# Shipyard

Shipyard 是一个轻量的 Webhook 自动构建发布服务：收到代码仓库（或任意系统）的 Webhook 回调后，依次完成 **拉取代码 → 构建 Docker 镜像 → 推送镜像 → 启动容器**，并在面板中实时展示每次构建的步骤状态、耗时与完整日志。

前端静态资源通过 `go:embed` 打包进二进制，最终产物只有一个可执行文件加一个 SQLite 数据库。

## 功能

- Webhook 触发自动构建，兼容 GitHub、GitLab、Gitea Push 回调与自定义 JSON
- 四步流水线：拉取代码、构建镜像、推送镜像、部署容器，失败即终止并把后续步骤标记为「跳过」
- 构建过程 SSE 实时推送，逐行日志在线查看，支持下载日志
- 多应用管理，同一应用串行执行，不同应用按 `MAX_PARALLEL` 并发
- 镜像标签模板：`{branch}` `{commit}` `{short}` `{date}` `{time}`
- 分支通配匹配、私有仓库凭据、构建参数、`.dockerignore`、多平台构建、无缓存构建
- 推送与部署可独立关闭；部署支持端口、环境变量、目录挂载、网络与重启策略
- 服务重启后自动把中断的运行标记为失败，不会永远停留在「进行中」
- 响应式界面，手机上自动转为卡片布局
- 单管理员登录保护，接口统一鉴权，令牌失效自动回到登录页

## 工作流程

1. 代码平台推送代码，向 `POST /hook/<webhook密钥>` 发起回调
2. Shipyard 按密钥找到应用，校验签名并从回调中解析分支与 commit
3. 命中监听分支且应用启用时，创建运行记录并入队，立即返回 `202`
4. Worker 依次执行：拉取代码 → 构建镜像 → 推送镜像 → 部署容器
5. 每一步的状态、日志、耗时通过 SSE 推送到前端并定期落库

拉取代码复用工作目录做增量更新（首次浅克隆，之后 `fetch --depth 1` 并强制切换分支）；构建上下文会跳过 `.git`，并遵循上下文根目录的 `.dockerignore`。

## 快速开始

### 方式一：直接运行二进制

要求：Go 1.26+、`git`、可访问的 Docker daemon（默认走 `/var/run/docker.sock`）。

```bash
go build -o shipyard .
SHIPYARD_HTTP_ADDR=:8080 \
SHIPYARD_DB_PATH=./shipyard.db \
SHIPYARD_WORK_DIR=./data/repos \
./shipyard
```

打开 `http://127.0.0.1:8080` 即可使用。首次启动若未设置管理员密码，服务会生成随机初始密码并打印在启动日志中；也可以显式指定：

```bash
SHIPYARD_ADMIN_PASSWORD='your-password' ./shipyard
```

### 方式二：Docker Compose

```bash
docker compose up -d --build
```

Compose 会挂载宿主机 `/var/run/docker.sock`，构建、推送和容器启动都直接使用宿主机 Docker daemon；SQLite 与代码缓存保存在 `shipyard-data` 数据卷（容器内 `/data`）。面板地址为 `http://127.0.0.1:8080`。

未设置管理员密码时，初始密码会打印在容器日志中：

```bash
docker compose logs shipyard | grep 初始密码
```

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `SHIPYARD_HTTP_ADDR` | `:8080` | HTTP 监听地址 |
| `SHIPYARD_DB_PATH` | `./shipyard.db` | SQLite 数据库文件路径 |
| `SHIPYARD_WORK_DIR` | `./data/repos` | 代码拉取工作目录，每个应用一个子目录 |
| `SHIPYARD_GIT_BIN` | `git` | git 可执行文件路径 |
| `SHIPYARD_MAX_PARALLEL` | `2` | 同时执行的流水线数量，范围 1–16 |
| `SHIPYARD_QUEUE_SIZE` | `64` | 等待队列长度，范围 1–4096，超出后返回 429 |
| `SHIPYARD_LOG_LIMIT_BYTES` | `524288`（512 KiB） | 单次运行入库日志上限，范围 4 KiB–16 MiB |
| `SHIPYARD_SSE_KEEPALIVE` | `30s` | SSE 保活间隔，设为 `0` 关闭 |
| `SHIPYARD_ADMIN_USER` | `admin` | 管理员用户名 |
| `SHIPYARD_ADMIN_PASSWORD` | 空 | 管理员密码；显式设置后每次启动都会重置为该值，留空则首次生成随机密码并打印到日志 |
| `SHIPYARD_SESSION_TTL` | `24h` | 登录会话有效期；会话存进程内存，重启后全部失效 |

时区通过 `TZ` 控制（镜像默认 `Asia/Shanghai`），影响日志时间与标签模板的 `{date}` / `{time}`。

## 使用说明

### 0. 登录面板

打开面板后需要先登录：

- 设置了 `SHIPYARD_ADMIN_PASSWORD`：使用 `SHIPYARD_ADMIN_USER`（默认 `admin`）和该密码登录。
- 未设置密码：首次启动会在日志中打印一次随机初始密码，例如 `首次启动已生成管理员账号 admin，初始密码: ...`。
- 忘记密码：设置 `SHIPYARD_ADMIN_PASSWORD` 后重启服务即可重置。
- 登录会话默认 24 小时，保存在进程内存中，服务重启后需要重新登录；侧边栏底部「退出」可主动登出。

### 1. 新建应用

在「应用管理」点击「新建应用」，按分组填写：

**代码源**

| 字段 | 说明 |
| --- | --- |
| 应用名称 | 必填，最长 64 字符 |
| 仓库地址 | 必填，HTTP(S) 或 SSH 形式的 git 地址 |
| 分支 | 默认 `main`；填 `*` 表示任意分支；支持 `release/*` 这类通配写法 |
| 仓库用户名 / 密码 | 私有仓库需要；编辑时留空表示沿用已保存的密码 |

**镜像构建**

| 字段 | 说明 |
| --- | --- |
| 镜像仓库 | 必填，不能带 `http://`，也不能带标签或 digest，例如 `ghcr.io/owner/app` |
| 标签模板 | 默认 `{short}`，可用占位符见下表 |
| Dockerfile | 相对「构建上下文」的路径，默认 `Dockerfile`；不能越出上下文目录 |
| 构建上下文 | 相对仓库根目录，默认 `.`（仓库根目录）；决定发送给 Docker daemon 的目录范围 |
| 构建参数 | 每行一个 `KEY=VALUE` |
| 目标平台 | 可选，例如 `linux/amd64`、`linux/arm64` |
| 不使用缓存 | 勾选后构建加 `--no-cache` 效果 |

标签模板占位符：

| 占位符 | 含义 |
| --- | --- |
| `{branch}` | 分支名（非法字符替换为 `-`，`*` 分支渲染为 `any`） |
| `{commit}` | 完整 commit SHA |
| `{short}` | commit SHA 前 7 位 |
| `{date}` | 日期，如 `20261231` |
| `{time}` | 时间戳，如 `20261231153000` |

示例：模板 `{branch}-{short}` + commit `eae7380...` + 分支 `main` → `ghcr.io/owner/app:main-eae7380`。

**Dockerfile 与构建上下文**

- 「构建上下文」决定发送给 Docker daemon 的目录，同时也是 Dockerfile 中 `COPY` / `ADD` 的根目录，必须是仓库内的相对路径，默认 `.` 即仓库根目录。
- 「Dockerfile」是相对**构建上下文**的路径，不是相对仓库根目录；同样不能使用 `..` 越出上下文。
- 上下文根目录下的 `.dockerignore` 生效（支持 `!` 例外）；`.git` 始终排除，Dockerfile 与 `.dockerignore` 始终打包。
- 上下文越小构建越快，建议指向具体子目录，并用 `.dockerignore` 排除 `node_modules`、测试产物等。

| 场景 | 构建上下文 | Dockerfile | 实际读取的文件 |
| --- | --- | --- | --- |
| Dockerfile 在仓库根目录 | `.` | `Dockerfile` | `<仓库>/Dockerfile` |
| 服务在子目录，Dockerfile 也在其中 | `backend` | `Dockerfile` | `<仓库>/backend/Dockerfile` |
| Dockerfile 放在仓库的 deploy 目录 | `.` | `deploy/Dockerfile` | `<仓库>/deploy/Dockerfile` |
| monorepo，前端独立构建 | `web` | `docker/Dockerfile` | `<仓库>/web/docker/Dockerfile` |

例如仓库根目录就是构建根：

```
repo/
├── Dockerfile
├── .dockerignore
├── go.mod
└── cmd/server/main.go
```

填「构建上下文 `.`、Dockerfile `Dockerfile`」，Dockerfile 里的 `COPY go.mod .` 相对仓库根目录。

如果只有子目录参与构建：

```
repo/
└── backend/
    ├── Dockerfile
    └── main.go
```

则「构建上下文 `backend`、Dockerfile `Dockerfile`」，此时 `COPY main.go .` 相对 `backend`，仓库根的其他文件不会进入构建上下文。

**镜像推送**

- 「推送镜像」开关关闭时，推送步骤直接标记为「跳过」
- 私有仓库填写仓库用户名 / 密码，构建完成后用该凭据推送
- 使用 `127.0.0.1:5000` 这类 HTTP 私有仓库时，需要在**宿主机 Docker daemon** 上配置 `insecure-registries`

**容器部署**

| 字段 | 说明 |
| --- | --- |
| 容器名称 | 留空时由应用名生成；同名容器会先停止并删除再创建 |
| 端口映射 | 每行一个，如 `8080:80`、`127.0.0.1:9000:9000` |
| 环境变量 | 每行一个 `KEY=VALUE` |
| 目录挂载 | 每行一个 `宿主机路径:容器路径[:ro]` |
| 网络 | 每行一个，可加入多个已存在的 Docker 网络；第一个作为主网络，其余在容器创建后依次接入 |
| 重启策略 | `no` / `always` / `on-failure` / `unless-stopped`，默认 `unless-stopped` |

保存后卡片上会出现 Webhook 地址、手动「构建」按钮以及「记录」「编辑」「删除」操作。

### 2. 手动构建

在应用卡片点击「构建」即可跳过 Webhook 直接触发一次完整流水线，触发方式会记为「手动」。

### 3. 配置 Webhook

每个应用创建时自动生成 48 位十六进制密钥，回调地址为：

```
http://<Shipyard 地址>/hook/<webhook密钥>
```

在应用卡片点击「Webhook」可复制地址与 curl 示例，也可以重置密钥（旧地址立即失效）。

**GitHub**：仓库 Settings → Webhooks → Add webhook

- Payload URL 填上面的地址
- Content type 选 `application/json`
- Secret 填应用详情里的 webhook 密钥
- 事件选择「Just the push event」

**GitLab**：Settings → Webhooks

- URL 填上面的地址
- Secret token 填 webhook 密钥
- 勾选 Push events

**Gitea**：仓库设置 → Web 钩子 → 添加 Web 钩子（Gitea）

- 目标 URL 填上面的地址
- 密钥填 webhook 密钥
- 触发条件选择 Push

**自定义调用**：

```bash
curl -X POST http://127.0.0.1:8080/hook/<webhook密钥> \
  -H 'Content-Type: application/json' \
  -d '{"branch":"main","commit":"eae7380","message":"deploy from ci"}'
```

支持的字段：

- 分支：`branch` 或 `ref`（`refs/heads/main` 会自动去掉前缀）
- 提交：`commit`、`sha`、`after` 任意一个
- 附加信息：`message`、`author`

请求体为空或不是 JSON 时同样会触发（适用于只做「拉最新代码」的场景）。分支匹配规则：应用配置为 `*`、回调分支为空、或两者一致时触发；配置包含通配符时按 glob 匹配。

回调响应：

| 状态码 | 含义 |
| --- | --- |
| `202` | 已创建运行并入队，返回 `run_id` |
| `200` + `ignored: true` | 非 push 事件、分支不匹配或应用已停用，未触发 |
| `401` | 签名或令牌校验失败 |
| `404` | Webhook 地址（密钥）无效 |
| `429` | 队列已满，本次运行已记为失败 |
| `400` | 回调体超过 1 MiB 或内容非法 |

### 4. 查看构建记录

「构建记录」页支持按应用与状态筛选、分页查看。点击「详情」可以查看：

- 触发时间、开始/结束时间、分支、commit、镜像、容器、耗时与错误原因
- 四个执行步骤的时间线与状态（成功 / 失败 / 跳过）
- SSE 实时日志，运行结束后会回拉完整日志；支持一键下载

进行中的运行不允许删除；删除历史记录不会删除已构建的镜像和正在运行的容器。

## REST API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health` | 健康检查（公开） |
| POST | `/api/auth/login` | 管理员登录（公开），返回会话令牌 |
| GET | `/api/auth/me` | 当前登录用户 |
| POST | `/api/auth/logout` | 登出并销毁当前令牌 |
| GET | `/api/events` | SSE 事件流（`ready` / `run_update` / `run_log`） |
| GET | `/api/projects` | 应用列表 |
| POST | `/api/projects` | 创建应用 |
| GET | `/api/projects/:id` | 应用详情 |
| PUT | `/api/projects/:id` | 更新应用（密码留空沿用旧值） |
| DELETE | `/api/projects/:id` | 删除应用（构建历史保留） |
| POST | `/api/projects/:id/runs` | 手动触发构建 |
| POST | `/api/projects/:id/secret` | 重置 Webhook 密钥 |
| GET | `/api/runs` | 构建记录列表，支持 `status`、`project_id`、`page`、`page_size` |
| GET | `/api/runs/:id` | 构建详情（含完整日志） |
| DELETE | `/api/runs/:id` | 删除构建记录（运行中不可删） |
| POST | `/hook/:token` | Webhook 回调入口 |

统一响应格式：

```json
{"code":0,"data":{}}
```

出错时 `code` 非 0，`message` 为中文原因。

除 `/api/health`、`/api/auth/login` 与 Webhook `/hook/:token` 外，所有接口都需要携带登录令牌：

```bash
curl -H "Authorization: Bearer <token>" http://127.0.0.1:8080/api/projects
```

SSE 受 EventSource 限制无法自定义请求头，可以用 `?access_token=<token>` 传递令牌。未登录或令牌失效统一返回 `401`，前端会自动回到登录页。

## 目录结构

```
.
├── main.go                  # 入口：装配配置、存储、事件总线、执行器与 HTTP 服务
├── internal
│   ├── api                  # Gin 路由、REST 接口、登录鉴权、Webhook 与 SSE
│   ├── auth                 # 密码哈希与会话令牌生成
│   ├── config               # 环境变量配置
│   ├── event                # 进程内事件总线（SSE 广播）
│   ├── gitx                 # git 拉取与日志包装
│   ├── model                # Project / Run / AuthUser 数据模型
│   ├── runner               # Docker 构建、推送、部署与构建上下文打包
│   ├── service              # 应用管理、流水线、运行记录
│   ├── store                # SQLite 初始化与 AutoMigrate
│   └── webhook              # 各平台回调解析与签名校验
├── web
│   ├── embed.go             # go:embed 静态资源
│   └── static               # 前端页面（原生 HTML/CSS/JS）
├── Dockerfile
└── docker-compose.yml
```

## 开发与测试

```bash
go build ./...
go vet ./...
go test ./...
```

前端没有构建步骤，修改 `web/static` 后重新编译二进制即可（静态资源已嵌入）。

## 注意事项

- **内置单管理员登录**：除登录、健康检查与 Webhook 外的接口都需要有效会话；Webhook 仍通过路径密钥鉴权，建议全站使用 HTTPS 并妥善保管密钥。
- Webhook 密钥就是回调凭据，泄露后请立即在应用里重置；签名头存在时会强制校验，未携带签名头的自定义请求仅依赖路径密钥。
- 仓库密码与镜像仓库密码以明文存储在 SQLite 中，请限制数据库文件与备份的访问权限。
- 容器挂载 `/var/run/docker.sock` 等同于宿主机 root 权限，Shipyard 应部署在可信环境。
- SSE 是长连接，反向代理需关闭响应缓冲（服务已返回 `X-Accel-Buffering: no`），例如 Nginx 配置 `proxy_buffering off;`，并适当调大 `proxy_read_timeout`。
- 部署采用「先停旧容器再建新容器」，没有滚动更新与自动回滚；更新失败时旧容器已被删除。
- 备份时同时保留 SQLite 数据库与 `WORK_DIR`（代码缓存，可重建，但保留能减少重新克隆）。

## 常见问题

**构建失败提示「无法连接 Docker daemon」**

确认 Docker 正在运行，且 Shipyard 有权限访问 socket：

```bash
docker version
docker info
```

容器部署时确认已挂载 `/var/run/docker.sock`。

**拉取私有仓库失败**

检查仓库地址、用户名与密码；编辑应用时密码输入框留空会沿用旧密码。SSH 地址需要运行用户已配置可用的 SSH key。

**Webhook 返回 `ignored`**

说明请求已到达但未触发构建：确认事件是 push、回调分支与应用监听分支一致、应用处于启用状态。

**推送镜像 401 / denied**

确认镜像仓库地址不带协议与标签，私有仓库填写了正确的用户名密码；自建 HTTP registry 需要宿主机 daemon 配置 `insecure-registries` 并重启 Docker。

**服务重启后记录显示失败**

这是预期行为：上次进程中断的排队/运行中任务会被统一标记为「服务重启，流水线中断」，重新触发即可。
