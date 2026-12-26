# bugodoc 后端统一开发文档（`apps/server`）

**Last Updated**: 2026-04-05  
**适用对象**: 后端工程师、全栈工程师、AI Agent  
**目标**: 用一份文档覆盖后端架构、配置、接口、SSR、数据模型、发布与排障，作为唯一后端事实口径。

---

本地密码登录支持完整邮箱或注册昵称。注册和修改昵称由数据库强制唯一（忽略英文大小写和首尾空格，已软删除账号仍保留其昵称）。含 @ 的输入按邮箱处理。昵称与邮箱共用登录失败计数及验证码，密码认证后须完成 TOTP。

工作区导入支持 CSV 工作表。单文件、文件夹与 ZIP 中的 CSV 均先转换为 XLSX，再使用既有 Excel 导入流程。普通数值可参与计算，前导零、超过 15 位的数字和公式样式的文本按原文保存。

## 1. 当前状态（结论先看）

截至 2026-02-28，后端主链路已可用：

1. 单体入口（API + 页面 SSR + SPA 托管 + SSR Worker 管理）。
2. 认证体系（local + LDAP provider）与 JWT/refresh 会话轮换。
3. 工作区协作（空间/节点/文档/修订/可见性/主题）。
4. 管理后台（用户、空间、文档、主题、系统配置、审计、operation token）。
5. 双 SSR：
   - 首页/分类页：Go 模板 SSR
   - 阅读页：Go 调 Node Worker SSR

仍在持续收口：

1. 阅读页 SSR 自动化一致性（M6）与性能/发布加固（M7）。
2. LDAP 改造 Phase 6（灰度、告警、回滚演练）。

---

## 2. 技术栈与分层约束

核心栈：

1. Go 1.26
2. Gin 1.11
3. GORM 1.31
4. SQLite / MySQL / PostgreSQL
5. JWT v5 + bcrypt
6. `gg` + `x/image` + `webp`（封面处理）
7. 自研 SSR 子进程池（Go 管理 Node Worker）

分层约束（必须遵守）：

1. `handler`：参数校验、HTTP 映射、错误协议。
2. `service`：业务规则、权限判断、审计编排。
3. `repository`：数据访问与事务边界。
4. `router.go`：依赖注入与路由注册唯一入口。

统一返回协议：`JsonResult(code/message/requestId/data)`。

### 2.1 强制代码规范（后端）

1. 分层边界必须清晰：
   - `handler` 只做参数校验、响应映射、错误模板选择
   - `service` 承载业务规则、权限判定、审计编排
   - `repository` 承载 SQL/GORM 细节与事务编排
2. 路由注册与依赖注入只能在 `apps/server/internal/server/router.go` 集中维护；禁止新增并行入口。
3. 业务代码禁止直接读取环境变量；统一通过 `config.Load()` 注入后的配置对象传递。
4. 错误语义必须落到 `JsonResult.code`，禁止在业务层散落“魔法字符串/魔法数字”错误码。
5. 错误映射必须统一走 `response`：
   - `service` 返回 `MappedError/AppError` 时，`handler` 只调用 `response.FromError(c, err)`。
   - 遗留 sentinel 错误需要在 `handler` 定义 `[]response.ErrorTemplateMapping`，并调用 `response.WriteMappedError(c, err, mappings...)`。
   - 禁止在 `handler` 散落重复 `switch errors.Is` 映射块；统一保留 `response.InternalError(c)` 兜底。
6. 高风险后台写操作（封禁/删除/角色变更/系统配置变更等）必须叠加 `RequireAdminOperationToken`。
7. 后台请求链路必须保留 `AttachAdminAuditContext`，并在审计记录中带 `request_id`。
8. 权限模型必须保持：
   - 管理端：`platform_admin` 与 `space_admin` 边界不可穿透
   - 协作端：`owner > collaborator > reader`
9. 认证链路必须保持：
   - 密码仅允许 `bcrypt` 哈希存储
   - refresh token 必须走服务端会话状态并支持旋转后旧 token 失效
10. Go 代码提交前必须 `gofmt`；复杂流程（鉴权、并发、回滚、兼容分支）需补充简洁函数和行内中文注释。
11. 错误日志强制规范（MUST）：
   - 只要进入 `error` 分支（`if err != nil`），必须在返回前将该错误写入请求上下文日志容器。
   - 统一 key：`errmsg`。
   - 统一方式：`logit.SetRequestAttrs(c.Request.Context(), logit.Error("errmsg", err))`。
   - 需要补充语义时，必须使用 wrap（示例：`fmt.Errorf("查询附件失败: %w", err)`）后再写入 `errmsg`。
   - 禁止仅写 `fmt.Sprintf(...%v, err)` 字符串而不保留原始 error 链。

### 2.2 强制代码规范（数据与迁移）

1. 业务对外 ID 统一使用语义化字段名（如 `UserID/SpaceID/DocumentID`），并保持 GORM `column` 标签与实际列名一致（`*_id`）。
2. SQLite 场景禁止无差别 `SELECT *` 扫描复杂时间字段模型；优先显式 `Select` 所需列并做归一化。
3. 多表写入（例如状态变更 + 审计 + 会话吊销）必须放在同一事务内，保证原子性。
4. 结构变更必须同步补齐三套迁移脚本（sqlite/mysql/postgres），并补迁移回归测试。
5. 涉及唯一约束、外键、排序语义的变更必须在迁移层显式表达，不能只依赖应用层校验。

---

## 3. 目录与入口速查

优先阅读文件：

1. `apps/server/cmd/server/main.go`
2. `apps/server/internal/config/config.go`
3. `apps/server/internal/server/router.go`
4. `apps/server/internal/server/web_spa.go`
5. `apps/server/internal/service/*`
6. `apps/server/internal/storage/*`
7. `apps/server/internal/ssr/*`

目录职责：

1. `cmd/server`：启动、日志、DB、SSR Worker 生命周期。
2. `internal/config`：环境变量解析与校验。
3. `internal/server`：router/handler/middleware/响应协议/模板。
4. `internal/service`：业务编排与策略。
5. `internal/storage`：迁移、模型、仓储。
6. `internal/ssr`：协议、进程、进程池、分发。

---

## 4. 运行时链路（从启动到请求）

### 4.1 启动链路

入口：`apps/server/cmd/server/main.go`

1. `loadDotEnvCandidates()` 尝试加载 `.env` 候选路径。
2. 调用 `config.Load()` 解析与校验配置。
3. 初始化日志 writer（stdout/file/both）。
4. 创建 `StartupState` 与 `SwitchHandler`，先监听 `APP_ADDR` 并挂载 Bootstrap HTTP，初始化期间展示「bugodoc 正在初始化」。
5. 若 `SSR_WORKER_ENABLED=true`，先 `validateSSRWorkerRuntime()` 再启动 WorkerPool；失败时 Bootstrap 页面进入 failed 状态。
6. 初始化数据库与迁移；迁移期间 `/startup` 与页面路由展示数据库初始化进度，`/api/startup/status` 返回启动快照。
7. 构建正式 router，`StartupState.MarkReady()` 后通过 `SwitchHandler` 原子切换到正式 Gin Router。

启动中间页与迁移进度方案详见 `2026-05-17_DATABASE_STARTUP_PROGRESS_TECHNICAL_PLAN.md`。

### 4.2 `.env` 与系统环境变量优先级

实现位置：`main.go` 的 `loadDotEnvCandidates()` + `loadDotEnvFile()`

加载候选顺序：

1. `.env`
2. `apps/server/.env`
3. `cmd/server/.env`
4. `apps/server/cmd/server/.env`

优先级规则：

1. 系统环境变量优先（已存在键不会被 `.env` 覆盖）。
2. `.env` 仅用于补缺。

### 4.3 请求链路

1. Gin 中间件（request_id、timeout、recovery、access_log、cors）。
2. handler -> service -> repository。
3. 统一 `JsonResult` 输出。

---

## 5. 配置系统（来源、默认值、消费点）

### 5.1 配置定义与校验来源

1. 配置定义与默认值：`apps/server/internal/config/config.go` 的 `Load()`。
2. 配置合法性校验：`config.go` 的 `Validate()`。
3. 环境变量示例：`apps/server/.env.example`。
4. 启动实际生效摘要：`main.go` 的 `server starting` 日志。

### 5.2 环境变量配置矩阵（含消费位置）

| 配置项 | 默认值 | 解析位置 | 主要消费位置 | 说明 |
| --- | --- | --- | --- | --- |
| `APP_ENV` | `development` | `config.Load()` | `main.go` | 生产环境触发更严格校验（如 JWT 密钥）。 |
| `APP_ADDR` | `:8080` | `config.Load()` | `http.Server.Addr` | 服务监听地址。 |
| `WEB_ORIGIN` | `http://localhost:3001` | `config.Load()` | `router`/handler | CORS 与默认页面链接构造。 |
| `WEB_SAME_ORIGIN` | false | config.Load() | 首页与阅读页 | 同一服务托管前端时设为 true。登录、注册、编辑和登录返回使用站内路径，适用于同时通过内网 IP 和公网域名访问。 |
| `AUTH_PASSKEY_ORIGIN` | 空 | config.Load() | Passkey 登录 | 设置为前端实际使用的完整来源，如 `https://docs.example.com`。本地开发使用 `http://localhost`，使用非默认端口时须写入端口。来源为空时关闭 Passkey。 |
| `WEB_DIST_DIR` | `apps/web/dist` | `config.Load()` | `web_spa.go` | SPA 托管目录。 |
| `DB_DRIVER` | `sqlite` | `config.Load()` | `storage.OpenDatabase` | 支持 sqlite/postgres/mysql。 |
| `DB_DSN` | sqlite 本地 DSN | `config.Load()` | `storage.OpenDatabase` | 数据源连接串。 |
| `DB_AUTO_MIGRATE` | `true` | `config.Load()` | `main.go` | 启动时是否执行迁移。 |
| `GORM_LOG_SQL` | `false` | `config.Load()` | `storage.OpenDatabase` | 是否输出 GORM SQL 执行日志；默认关闭，排查数据库问题时显式开启。 |
| `JWT_SECRET` | `plaindoc-dev-secret` | `config.Load()` | AuthService/JWT | 生产必须替换。 |
| `JWT_ACCESS_TOKEN_TTL` | `15m` | `config.Load()` | `authHandler`/AuthService | access token TTL。 |
| `JWT_REFRESH_TOKEN_TTL` | `168h` | `config.Load()` | `authHandler`/AuthService | refresh token TTL。 |
| `AUTH_DEFAULT_PROVIDER` | `local` | `config.Load()` | `AuthLoginOrchestrator` | local/ldap 入口路由默认 provider。 |
| `AUTH_LDAP_*` | 见 `config.go` | `config.Load()` | LDAP provider 构建 | LDAP 主机、TLS、DN、过滤器、超时等。 |
| `SSR_WORKER_ENABLED` | `false` | `config.Load()` | `main.go` | 是否启用阅读 SSR 子进程链路。 |
| `SSR_WORKER_EXEC` | `node` | `config.Load()` | `validateSSRWorkerRuntime`/worker process | Node 可执行命令；当执行文件名为 `node` / `node.exe` 时，Worker 启动会自动注入 `--no-opt` 规避当前 Node/V8 优化器原生崩溃。 |
| `SSR_WORKER_ENTRY` | 空字符串 | `config.Load()` | `validateSSRWorkerRuntime`/worker process | Worker 入口 JS 文件路径。 |
| `SSR_WORKER_COUNT` | `2` | `config.Load()` | `pool.New().Start()` | 常驻 worker 数量。 |
| `SSR_RENDER_TIMEOUT` | `1500ms` | `config.Load()` | `worker.Process.Render()` | 单次渲染超时。 |
| `SSR_WORKER_START_TIMEOUT` | `5s` | `config.Load()` | `pool.Start` context | 启动与握手超时。 |
| `SSR_WORKER_MAX_PAYLOAD_BYTES` | `1MB` | `config.Load()` | `worker.Process.Render()` | Go 发送给 Worker 的单次请求 payload 限制；支持纯字节数或 `KB/MB/GB`、`KiB/MiB/GiB`，单位按 1024 进制解析。 |
| `SSR_WORKER_MAX_RESPONSE_BYTES` | `16MB` | `config.Load()` | `stdioCodec.ReadJSON()` | Worker 返回给 Go 的单次响应 payload 限制，避免大 EPUB 阅读页 SSR HTML 被 1MiB 请求上限误杀；支持同样的字节单位。 |
| `SSR_PROTOCOL_VERSION` | `v1` | `config.Load()` | handshake/request version | Go 与 Worker 协议版本。 |

### 5.3 数据库系统配置（`system_configs`）键与消费点

这些配置不是环境变量，而是后台可在线编辑配置（`/api/admin/system-configs`）：

| 配置键 | 读取服务 | 校验服务 | 作用 |
| --- | --- | --- | --- |
| `auth` | `AuthRegistrationPolicyService`、`AuthRiskPolicyService`、LDAP 相关服务 | `AdminSystemConfigService.validateAuthConfig`（含 `validateAuthRiskControlConfig`） | 登录模式、provider 列表、break-glass、认证风控（验证码/封禁）策略。 |
| `site` | `AuthRegistrationPolicyService` | `validateSiteConfig` | 站点级开关（如注册策略叠加）。 |
| `image-hosting` | `ImageHostingService.GetConfig` | `validateImageHostingConfig` | 图床 provider 与参数。 |
| `sitemap` | `SitemapService.GetConfig` | `validateSitemapConfig` | sitemap 生成策略。 |
| `data-retention` | `DataRetentionCleanupService.ResolvePolicy` | `validateDataRetentionConfig` | 后台数据清理策略：审计/验证码/风控/会话/附件/图片资源，以及文档历史版本保留数量。 |
| `onlyoffice` | `OnlyOfficeConfigService.GetConfig` | `validateOnlyOfficeConfig` | ONLYOFFICE Docs 开关、Document Server 地址、callback 外链地址、JWT 密钥。 |
| `homepage.ssr.anonymous_cache` | `HomeService.resolveAnonymousCacheControl` | `validateHomepageAnonymousCacheConfig` | 首页匿名缓存头策略。 |
| `editor`、`security` | 对应服务按需读取 | 对应 validator | 编辑器与安全策略配置项。 |

校验实现文件：`apps/server/internal/service/admin_system_config_service.go`。

`image-hosting` 额外约束：

1. 图片链路读取 `imageUploadPathTemplate`，附件链路读取 `attachmentUploadPathTemplate`。
2. 历史字段 `uploadPathTemplate` 仅作为兼容输入；归一化时会继续喂给图片模板，并把附件模板自动迁移到 `attachments/` 前缀。
3. Office 初始化、文档附件上传、Office HTML 渲染落盘都属于附件链路，不能再复用图片模板。
4. Office 历史版本恢复会重新读取源文件 blob 并提交 HTML 渲染，读取路径必须按 `file_blobs.storage_provider` 分流，不能假设源文件一定在本地 `uploads`。

`data-retention` 额外约束：

1. 默认启用自动清理，默认每 60 分钟执行一次。
2. `cleanupTables` 支持 `document_revisions`；启用后会清理 Markdown 历史表 `document_revisions` 和 Office 文件历史表 `document_file_revisions`。
3. `documentRevisionRetentionCount` 默认 `30`，表示每个文档保留最近 30 份历史记录，超过部分按 `version DESC, created_at DESC, id DESC` 保留最新、删除更旧记录。
4. `document_revisions` 清理完成后必须立即补偿回收因此变成无引用的 `file_blobs`，即使未启用 `document_attachments` 也不能让 Office 旧历史版本源文件残留。
5. `document_attachments` 仍负责“已删除文档”的附件引用清理，以及剩余 orphan `file_blobs` 的补偿回收。
6. 手动清理入口仍为 `POST /api/admin/system-configs/data-retention/cleanup/run`，必须使用 operation token。

---

## 6. API 功能域总览

### 6.1 认证与会话

1. `POST /api/auth/register`
2. `POST /api/auth/login`
3. `POST /api/auth/mfa/verify`
4. `POST /api/auth/refresh`
5. `GET /api/auth/me`
6. `POST /api/auth/logout`
7. `GET /api/auth/options`

说明：

1. 登录支持 `identifier + provider`，兼容旧 `email`。
2. refresh token 使用服务端会话状态。每次续签轮换会话，已轮换的刷新令牌不能再次使用。浏览器可用 HttpOnly 刷新 Cookie 请求 `/api/auth/refresh`，已有显式令牌调用仍可通过请求头、JSON 或 Bearer 发送。缺少刷新凭据时返回 `data.reason = "missing_refresh_token"`。
3. 注册和密码登录的第一步返回 `mfa` 挑战。通过 `/api/auth/mfa/verify` 提交 `challengeToken` 和六位动态码后才签发会话。注册在完成绑定时创建账号。已有账号、后台创建的账号和 LDAP 账号在首次通过密码认证且未绑定时进入设置流程。
4. TOTP 密钥和待验证挑战加密保存在数据库中，迁移 0039 和 0040 覆盖 SQLite、MySQL 和 PostgreSQL。部署实例使用同一 `JWT_SECRET` 解密已绑定的密钥。同一个账号在挑战有效期内共享动态码失败次数，已使用的时间步不能重放。会话携带二次验证标记，升级后已有会话需重新登录。
5. 平台管理员用 `PUT /api/admin/users/:userId/login-ips` 保存账号的 `ipAddresses`，请求需要绑定到该用户的 `user.update_login_ips` 一次性 operation token，更新会写入审计。白名单支持多个独立 IPv4 或 IPv6 地址，空数组表示不限制。
6. 登录、二次验证、刷新会话和识别已登录身份时按请求来源 IP 校验白名单。经过反向代理的部署通过 `GIN_TRUSTED_PROXIES` 配置受信代理范围，由代理通过 `X-Forwarded-For` 或 `X-Real-IP` 转发真实客户端地址。
7. 平台管理员用 `POST /api/admin/users/:userId/reset-mfa` 重置指定账号的 Google Authenticator 绑定。请求需要绑定到该用户的 `user.reset_mfa` 一次性 operation token，重置会写入审计。重置会吊销原有会话，使待验证挑战失效并删除已绑定的 Passkey。账号下次通过密码认证后需要重新绑定 Google Authenticator，登录 IP 白名单继续生效。
8. 迁移 0041 为用户增加二次验证版本。重置绑定时递增版本，使该账号此前签发的登录令牌在重新绑定后仍然失效。SQLite、MySQL 和 PostgreSQL 的迁移脚本都提供该字段。
9. 首页、分类、搜索、阅读和分享页的浏览器导航在访问 Cookie 失效后可使用有效刷新 Cookie 续签。携带会话 Cookie 的响应禁止共享缓存。预取、显式 Bearer 和普通 API GET 保留原有处理方式。`/api/auth/me` 检查当前会话记录。网页和 API 退出都会尝试吊销本次请求携带的会话凭据，即使访问 Cookie 已过期。

#### Passkey 接口

| 接口 | 请求和响应 |
| --- | --- |
| `GET /api/auth/options` | 返回 `passkeyEnabled`，供登录页决定是否提供 Passkey 入口。 |
| `POST /api/auth/passkeys/login/options` | 接收 `{}`，返回 `{ challengeToken, publicKey }`。浏览器使用可发现凭据选择账号。 |
| `POST /api/auth/passkeys/login/verify` | 接收 `{ challengeToken, credential }`。通过签名、用户验证和账号策略校验后返回标准会话并设置现有会话 Cookie。 |
| `GET /api/auth/passkeys` | 返回当前用户的 `{ enabled, passkeys }`。列表项包含 ID、名称、创建时间和最近一次使用时间。 |
| `POST /api/auth/passkeys/register/options` | 接收 `{}`，返回 `{ challengeToken, publicKey }`。仅开放给十分钟内完成认证的会话。 |
| `POST /api/auth/passkeys/register/verify` | 接收 `{ challengeToken, credential, name? }`，验证通过后返回新增的 Passkey。 |
| `DELETE /api/auth/passkeys/:passkeyId` | 删除当前用户的指定凭据。 |

- Passkey 使用 WebAuthn。站点限制以 `AUTH_PASSKEY_ORIGIN` 为准，RP ID 取配置来源的主机名。写入及验证要求匹配的请求 `Origin`，WebAuthn 响应同时校验客户端来源和 RP ID。迁移 0044 在 SQLite、MySQL 和 PostgreSQL 中创建凭据及短期挑战表。凭据由服务端使用 `JWT_SECRET` 派生密钥加密。
- 绑定要求设备验证用户身份并生成可发现凭据。登录验证设备上的用户操作和用户身份，消费两分钟内的一次性挑战并校验账号状态与登录 IP 后签发会话。通过 Passkey 登录无需再提交 TOTP。匿名登录挑战受服务端实例级限流。
- 站点仅使用 LDAP 登录时关闭 Passkey。具有本地密码的账号可在本地或混合登录模式下绑定并使用 Passkey，仅由 LDAP 管理的账号继续通过 LDAP 密码和 TOTP 登录。
- 在 `apps/server` 执行 `go test ./internal/server -run '^TestRouter_AuthPasskey' -count=1`。SQLite 路由测试使用真实签名，覆盖登录会话、设备验证、来源校验、挑战重放、IP 白名单、凭据移除以及重置后的失效。

### 6.1.1 认证风控（验证码 + 临时封禁）

入口与核心文件：

1. HTTP 接入：`apps/server/internal/server/handler/auth.go`
   - 预检：`checkAuthRisk(...)`
   - 结果回写：`recordAuthRisk(...)`
   - 错误映射：`authRegisterErrorMappings` / `authLoginErrorMappings` / `authRefreshErrorMappings` / `authMeErrorMappings` + `response.WriteMappedError(...)`
2. 策略解析：`apps/server/internal/service/auth_risk_policy_service.go`
3. 状态机执行：`apps/server/internal/service/auth_risk_control_service.go`
4. 配置校验：`apps/server/internal/service/admin_system_config_service.go`（`validateAuthRiskControlConfig`）

请求/响应协议扩展：

1. 登录/注册请求体新增可选字段：`captchaId`、`captchaAnswer`。
2. 新增错误码：
   - `1008` `CAPTCHA_REQUIRED`
   - `1009` `CAPTCHA_INVALID`
   - `1010` `AUTH_TEMPORARILY_LOCKED`
3. 错误 `data` 字段：
   - 验证码会话：`captchaId`、`captchaImageDataUrl`、`level`、`expiresInSeconds`
   - 其中 `level` 为验证码字符数量（位数），例如 `4/5/6`
   - 封禁反馈：`lockedUntil`、`retryAfterSeconds`

风险主体维度：

1. 登录：`IP`、`identifier`、`IP+identifier` 并行计数，取最高风险级别。
2. 注册：`email`、`IP+email` 计数，避免同出口 IP 的不同新用户相互污染。
3. 所有主体键写库前会做 HMAC-SHA256，不落明文。

默认策略（可被系统配置覆盖）：

1. 登录阈值：`3/6/9` 触发 L1/L2/L3 验证码，`12` 触发 24h 封禁。
2. 注册阈值：`2/5/8` 触发 L1/L2/L3 验证码，`10` 触发 24h 封禁。
3. 统计窗口：`15m`；验证码 TTL：`120s`；封禁时长：`24h`。

验证码实现：

1. 使用 `github.com/mojocn/base64Captcha` 的 `DriverDigit` 生成图片验证码。
2. 落库字段 `auth_captcha_challenges.level` 记录验证码字符数量，不记录风险等级编号。

`system_configs.auth.riskControl` 配置来源：

1. 写入入口：`PUT /api/admin/system-configs/auth`。
2. 读取消费：`AuthRiskPolicyService.Resolve(...)`。
3. 支持字段：
   - `enabled`
   - `windowSeconds`
   - `lockSeconds`
   - `captcha.ttlSeconds`
   - `loginThresholds.{l1,l2,l3,lock}`
   - `registerThresholds.{l1,l2,l3,lock}`

关联核心表（本功能新增）：

1. `auth_risk_states`
   - 主用途：按 `scene + subject_type + subject_hash` 维护风险窗口状态。
   - 关键列：`attempt_count`、`failed_count`、`captcha_fail_count`、`lock_until`、`window_started_at`。
2. `auth_captcha_challenges`
   - 主用途：管理验证码会话生命周期与一次性消费。
   - 关键列：`captcha_id`、`scene`、`subject_hash`、`level`、`answer_hash`、`answer_salt`、`expires_at`、`consumed_at`、`issued_ip_hash`。

### 6.2 工作区与文档协作

1. `GET/POST /api/spaces`
2. `GET /api/spaces/:spaceId`
3. `GET /api/spaces/:spaceId/tree`
4. `POST /api/spaces/:spaceId/nodes`
5. `PATCH /api/nodes/:nodeId`
6. `POST /api/nodes/:nodeId/move`
7. `DELETE /api/nodes/:nodeId`
8. `GET/PUT /api/docs/:docId`
9. `GET /api/docs/:docId/revisions`
10. `GET /api/docs/:docId/revisions/:revisionId`
11. `POST /api/docs/:docId/revisions/:revisionId/restore`
12. `PUT /api/spaces/:spaceId/visibility`
13. `PUT /api/docs/:docId/visibility`
14. `PUT /api/docs/:docId/theme`
15. `POST /api/docs/:docId/remote-images/localize`
16. `GET /api/docs/:docId/onlyoffice/edit-config`
17. `GET /api/docs/:docId/onlyoffice/source`
18. `POST /api/docs/:docId/onlyoffice/callback`
19. `POST /api/spaces/:spaceId/imports`
20. `GET /api/docs/:docId/imported-original`

#### 文档 API v1

官网的 `/api-docs` 公开展示认证说明、接口参数和 curl 示例。页面由 Go 模板渲染，接口条目维护在 `apps/server/internal/server/view/api_docs_catalog.go`。修改 `/api/v1` 时同步更新对应条目，路由回归测试会核对文档与实际接口覆盖范围。

登录后打开「个人设置 → API 密钥」，为自动化单独选择需要的权限。请求使用 `Authorization: Bearer <API 密钥>`。API 逐次检查账号状态、登录 IP 白名单、密钥权限和用户当前的空间或文档权限。个人密钥适用于以下 `/api/v1` 路由，密钥管理使用登录会话。

| 密钥权限 | 可调用的操作 |
| --- | --- |
| `documents:read` | 列出空间和目录，搜索文档，读取文档和历史元数据，列出模板及附件；读取正文另需文档的复制权限。 |
| `documents:create` | 新建 Markdown；与 `documents:files` 同时授予时可新建空白 Word 或 Excel。 |
| `documents:update` | 覆盖、追加或恢复 Markdown 与纯文本正文。 |
| `documents:manage` | 新建目录，改名、移动、排序、删除节点，更改文档阅读标识。 |
| `documents:files` | 导入文件，替换或恢复源文件，上传和删除附件。 |
| `documents:export` | 下载文档、历史版本和附件；下载另需文档的导出权限。 |

JSON 请求使用 `Content-Type: application/json`，请求体最大 8 MiB。上传使用 `multipart/form-data`。JSON 响应为 `{ code, message, requestId, data }`，成功时 `code` 为 `0`。密钥无效返回 HTTP 401，权限不足或缺少文档密码返回 403，参数或密码错误返回 400，资源不存在返回 404，冲突返回 409，体积超限可返回 413，正文类型不符返回 415，密码尝试限流返回 429。

加锁文档的正文、修订、文件与附件操作使用 `X-Document-Password` 请求头。覆盖和追加正文也接受 JSON 字段 `documentPassword`，同时给出时优先使用该字段。只读取文档元数据可直接查看 `locked` 标记。加锁文档暂不出现在搜索结果中。递归删除遇到加锁文档会中止，单独删除时可验证密码。

下面的路由省略共同前缀 `/api/v1`。使用空间 ID、节点 ID、文档 ID 和修订 ID 作为对应参数。目录返回的 `id` 是节点 ID，`documentId` 是文档 ID。文档详情返回 `nodeId` 和 `docId`。阅读标识用于页面链接。

##### 查找和读取文档

| 方法与路径 | 权限 | 参数 | 成功响应中的 `data` |
| --- | --- | --- | --- |
| `GET /spaces` | `documents:read` | 查询 `page`、`pageSize`。 | `{ items, pagination }`，每项包含 `id`、`name`、`visibility`、`updatedAt`。 |
| `GET /spaces/:spaceId/tree` | `documents:read` | 空间 ID。 | `{ space, items }`，`items` 是经权限过滤的树，包含 `id`、`title`、`type`、`sort`、`children`，文档节点带 `documentId`。 |
| `GET /documents/search` | `documents:read` | 查询 `q` 必填，1–200 个字符，可选 `page`、`pageSize`。 | `{ items, pagination }`，跨空间返回命中项的文档 ID、空间、标题、阅读标识和更新时间。 |
| `GET /documents/:docId` | `documents:read` | 查询 `includeContent` 默认为 `false`。 | `docId`、`nodeId`、`spaceId`、`title`、文件类型、`version`、`contentVersion`、`locked`、`canCopy`、`canExport` 等。设置 `includeContent=true` 后，在满足复制和密码权限时返回 `contentMd`，或返回已生成的 Office 预览 `contentHtml`。 |
| `GET /document-templates` | `documents:read` | 可选 `sceneKey`、`keyword`、`page`、`pageSize`。 | `{ items, pagination }`，返回已启用模板的 `templateId`、名称和说明。 |

以上分页从第 1 页开始，`pageSize` 默认 20，最多 100，`pagination` 包含 `page`、`pageSize`、`total`。原文件节点通过 `importedFileKind` 区分 `text`、`image` 或 `unsupported`。图片和保留的原文件可通过下载接口读取原始字节。没有可用文本正文时，`includeContent=true` 返回 400。

##### 新建、导入与管理目录

| 方法与路径 | 权限 | 参数 | 成功响应中的 `data` |
| --- | --- | --- | --- |
| `POST /spaces/:spaceId/documents` | `documents:create` | JSON `title` 必填，最多 255 个字符。可选 `parentId`、`documentIdentifier`、`format`。默认 `markdown`，可用 `templateId` 选择模板，显式 `contentMd` 优先。 | HTTP 201，`{ nodeId, docId, version }`，初始版本为 1。 |
| `POST /spaces/:spaceId/folders` | `documents:manage` | JSON `title` 必填，最多 255 个字符，可选 `parentId`。 | HTTP 201，`{ nodeId }`。 |
| `POST /spaces/:spaceId/imports` | `documents:files` | 表单 `files` 可重复，也接受单文件字段 `file`。可选 `parentId`（兼容 `targetNodeId`）、`autoExtractTitle` 和 `folderManifest`。 | `{ totalCount, successCount, failedCount, items, failureItems, createdNodes }`。HTTP 200 表示请求已处理，可通过逐项状态判断部分失败。 |
| `PATCH /nodes/:nodeId` | `documents:manage` | JSON `title`、`parentId`、`sort` 至少提供一个。`parentId: null` 或空字符串移动到根目录，`sort` 为非负整数。 | `{}`。 |
| `POST /nodes/:nodeId/move` | `documents:manage` | JSON `targetIndex` 必填，为从 0 开始的非负同级索引。可选 `targetParentId`，省略或设为 `null` 时移动到根目录。 | `{}`。 |
| `DELETE /nodes/:nodeId` | `documents:manage` | 查询参数 `recursive` 默认 `false`。单独删除锁定文档需提供密码。 | `{}`。非空节点需显式传入 `recursive=true`，否则返回 409。 |
| `PATCH /documents/:docId/identifier` | `documents:manage` | JSON `identifier`，传 `null` 或空字符串可恢复系统标识。 | `{ documentId, identifier?, readerUrl }`。 |

新建或导入时省略 `parentId` 会使用空间根目录。文档阅读标识同空间内唯一，最长 80 个字符，自动转为小写，允许字母、数字、点和连字符，首尾为字母或数字，并避开 `admin` 等保留词。

`format` 也可设为 `docx` 或 `xlsx` 以新建空白 Word 或 Excel，需启用 ONLYOFFICE，并同时授予 `documents:create` 与 `documents:files`。请求还可设置父节点或阅读标识。PDF、PPT、图片和其他文件走导入接口。启用 ONLYOFFICE 时，可识别的 Word、Excel 和 PDF 保留为原生文档。关闭 ONLYOFFICE 时，成功转换的 Word 和 Excel 会生成 Markdown。图片及无法预览的原文件保留原始字节。

`folderManifest` 是 JSON 字符串，包含与 `files` 顺序一一对应的 `paths` 和可选的目录列表 `directories`，路径须包含共同的上传根目录。每次最多 200 个上传文件，每个 32 MiB，multipart 请求体上限 160 MiB，ZIP 展开数据上限 128 MiB。导入结果中保留的原文件也具有 `createdNodes[].documentId` 和 `items[].createdDocumentId`，可直接用于查询或下载。

##### 正文、源文件与历史版本

| 方法与路径 | 权限 | 参数 | 成功响应中的 `data` |
| --- | --- | --- | --- |
| `PUT /documents/:docId` | `documents:update` | JSON `baseVersion` 和 `contentMd` 必填。覆盖 Markdown 或纯文本，空字符串清空正文。 | `{ docId, version, updatedAt }`。 |
| `POST /documents/:docId/append` | `documents:update` | JSON `baseVersion` 和非空 `contentMd` 必填。将内容原样接到末尾，需要换行时显式传入 `\n` 或 `\n\n`。 | `{ docId, version, updatedAt }`。 |
| `PUT /documents/:docId/source` | `documents:files` | 表单 `file` 与正整数 `baseContentVersion` 必填。文件最多 32 MiB。 | `{ docId, version, contentVersion, fileName, updatedAt }`。 |
| `GET /documents/:docId/revisions` | `documents:read` | 查询 `page`、`pageSize`，默认第 1 页、30 条，最多每页 100 条。 | `{ items, page, pageSize }`。每条含修订 ID、版本号、基础版本、格式、编辑者和时间，文件修订也包含文件名及 MIME 类型。 |
| `GET /documents/:docId/revisions/:revisionId` | `documents:read` | 查询 `includeContent` 默认 `false`。 | 修订元数据。对有复制权限的用户，文本修订可用 `includeContent=true` 返回 `contentMd`；文件修订返回 `file` 元数据。 |
| `POST /documents/:docId/revisions/:revisionId/restore` | `documents:update` | JSON `baseVersion`。从 Markdown 或纯文本修订恢复正文。 | `{ docId, version, updatedAt }`。 |
| `POST /documents/:docId/revisions/:revisionId/restore-source` | `documents:files` | JSON `baseContentVersion`。使用同一文档的文件修订恢复源文件。 | `{ docId, version, contentVersion, fileName, updatedAt }`。 |

替换源文件时，原生 Word、Excel、PDF 必须保持文档格式，导入的图片、PPT 及其他保留原文件须使用相同扩展名。覆盖、追加、替换和恢复都会创建新修订。文本写入使用最近一次查询或成功响应中的 `version`，源文件写入使用 `contentVersion`。版本不匹配时，服务返回 409 和 `data.currentVersion` 或 `data.currentContentVersion`，本次写入不会提交。使用 MySQL 时，追加结果超过 `MEDIUMTEXT` 的 16,777,215 字节上限也会返回 413。

##### 附件和下载

| 方法与路径 | 权限 | 参数 | 成功响应 |
| --- | --- | --- | --- |
| `GET /documents/:docId/download` | `documents:export` | 文档 ID 和必要的密码。 | Markdown 或纯文本、Office 源文件、图片或导入原文件。 |
| `GET /documents/:docId/revisions/:revisionId/download` | `documents:export` | 文档 ID、修订 ID 和必要的密码。 | 该版本的正文文件或源文件。 |
| `GET /documents/:docId/attachments` | `documents:read` | 文档 ID 和必要的密码。 | `data.items`，含 `attachmentId`、文件名、MIME 类型、字节数及预览信息。 |
| `POST /documents/:docId/attachments` | `documents:files` | 表单 `file` 必填，最多 100 MiB。 | `data` 为附件信息。 |
| `DELETE /documents/:docId/attachments/:attachmentId` | `documents:files` | 文档和附件 ID 以及必要的密码。执行逻辑删除。 | `data` 为 `{}`。 |
| `GET /documents/:docId/attachments/:attachmentId/download` | `documents:export` | 文档和附件 ID 以及必要的密码。 | 附件文件。 |

本地下载直接返回字节流和 `Content-Disposition`。对象存储文件可返回 JSON `data.downloadUrl`；客户端随后单独请求该地址，省略 Bugodoc 的 `Authorization` 和 `X-Document-Password` 请求头。导入原文件和普通文档附件都有各自的下载路径。

##### 调用示例

示例使用 Bash、curl 和 jq。设置 `BUGODOC_URL` 与 `BUGODOC_API_KEY`，从空间列表中取得 `SPACE_ID`，从目录或导入响应中取得待替换的 `FILE_DOC_ID`。

```bash
API="${BUGODOC_URL%/}/api/v1"
auth=(-H "Authorization: Bearer $BUGODOC_API_KEY")
json=(-H 'Content-Type: application/json')

curl --fail-with-body -sS "${auth[@]}" "$API/spaces?page=1&pageSize=20"
curl --fail-with-body -sS "${auth[@]}" "$API/spaces/$SPACE_ID/tree"

created=$(curl --fail-with-body -sS "${auth[@]}" "${json[@]}" \
  -X POST "$API/spaces/$SPACE_ID/documents" \
  -d '{"title":"每日记录","contentMd":"# 今日进展"}')
doc_id=$(jq -er '.data.docId' <<< "$created")
version=$(jq -er '.data.version' <<< "$created")

overwritten=$(curl --fail-with-body -sS "${auth[@]}" "${json[@]}" \
  -X PUT "$API/documents/$doc_id" \
  -d "$(jq -n --argjson v "$version" '{baseVersion:$v,contentMd:"# 今日进展\n已完成审核。"}')")
version=$(jq -er '.data.version' <<< "$overwritten")

curl --fail-with-body -sS "${auth[@]}" "${json[@]}" \
  -X POST "$API/documents/$doc_id/append" \
  -d "$(jq -n --argjson v "$version" '{baseVersion:$v,contentMd:"\n\n已同步给团队。"}')"

file_info=$(curl --fail-with-body -sS "${auth[@]}" "$API/documents/$FILE_DOC_ID")
content_version=$(jq -er '.data.contentVersion' <<< "$file_info")
curl --fail-with-body -sS "${auth[@]}" -X PUT "$API/documents/$FILE_DOC_ID/source" \
  -F "baseContentVersion=$content_version" -F 'file=@./latest.docx'
```

##### 密钥管理与迁移

个人密钥管理由当前用户的有效登录会话认证。

| 方法与路径 | 参数与结果 |
| --- | --- |
| `GET /api/admin/me/api-keys` | 返回 `{ items }`，每项包含 `id`、`name`、`scopes`、`createdAt`、`lastUsedAt`。 |
| `POST /api/admin/me/api-keys` | 接收 `{ name, scopes }`。名称最多 64 个字符，至少选一个权限。仅本次响应返回 `{ key, token }`。 |
| `DELETE /api/admin/me/api-keys/:keyId` | 撤销本人的密钥并返回 `{ id }`。 |

迁移 0046 在 SQLite、MySQL 和 PostgreSQL 中创建 `document_api_keys`。迁移 0047 加入读取、目录管理、文件和导出权限，旧密钥继续使用原有授权。使用新权限需创建并配置相应密钥。回滚到 0046 前须处理仅持有新权限的密钥，旧表约束会阻止无法保留有效授权的回滚。服务端存储 SHA-256 摘要，创建和撤销会记录审计。撤销或管理员重置二次验证会使密钥失效，`lastUsedAt` 记录最近一次通过密钥与操作范围校验的时间。

在 `apps/server` 运行 `go test ./internal/server -run '^TestRouter_DocumentAPI' -count=1` 验证接口、作用域与实时权限、密码、版本冲突、文件与附件读写。运行 `go test ./internal/storage -run '^TestMigrateDocumentAPIKeyScopesPreservesLegacyGrants$' -count=1` 验证 SQLite 的旧密钥兼容性。

#### 文档查看密码

1. `GET /api/docs/:docId/lock` 返回 `locked` 与 `canManage`。拥有写权限的文档创建者可用 `PUT /api/docs/:docId/lock` 设置或更换查看密码。历史文档没有创建者时，由拥有写权限的空间拥有者管理。请求体为 `{"password":"..."}`，传入 `{"password":null}` 移除密码。密码长度为 6 至 72 个 UTF-8 字节。
2. `POST /api/docs/:docId/unlock` 接收 `{"password":"..."}`。阅读页和分享页提供同源解锁表单。服务先校验现有文档或分享权限，再校验查看密码。验证成功颁发有效期一小时的 HttpOnly Cookie，并绑定当前查看者、文档及密码代次。更换或移除密码之后，旧的解锁状态失效。
3. 迁移 0045 为 SQLite、MySQL 和 PostgreSQL 创建 `document_passwords`。数据库保存 bcrypt 哈希和随机代次。部署实例使用同一 `JWT_SECRET` 验证解锁令牌。正文、历史版本、文件、应用托管的本地资源和 ONLYOFFICE 配置读取都遵循查看密码。锁定阅读页只返回解锁表单，启用禁止缓存策略。
4. 已上锁文档暂时退出检索和站点地图。Bleve 候选在发回标题与摘要之前按数据库中的当前锁状态过滤。设置或移除密码时，同一事务会入队索引同步。空间内仍有上锁文档时，整空间导出与已有导出包的下载均暂停。
5. 本地原始资源地址有上锁文档引用时，须通过其中一个关联文档的普通读权限与查看密码检查。另一篇文档引用同一个原始地址时，该地址仍受保护，按文档授权的附件入口可以继续读取自己有权访问的文件。已下载的副本和第三方公开资源由各自存储位置控制。

工作区文件与文件夹导入：

1. 使用现有工作区导入权限与 `multipart/form-data` 入口。可选字段 `folderManifest` 包含 `paths`（按顺序对应 `files`）与 `directories`（浏览器可提供的目录路径）。所有路径都包含同一个上传根目录，服务端校验路径与目标目录。省略 `folderManifest` 时使用原有单文件和压缩包导入流程。
2. 普通文件、文件夹和 ZIP 的导入都按文件路径创建目录条目。Markdown 和受支持的 Office 文件复用各自的文档存储。作为纯文本导入的文件沿用 Markdown 文档的版本和编辑接口，同时通过 `importedFileKind: "text"` 标记正文按原样显示。
3. 无法预览的格式或无法解析的文件作为 `type: "doc"`、`importedFileKind: "unsupported"` 的目录条目保留名称和原始字节。原文件使用受保护的本地附件存储，条目复用文档读权限和导出权限。下载以原文件名发送，记录 `download` 事件。升级前仅保留名称的条目需要重新上传原文件才可下载。
4. 可解码的 PNG、JPEG、GIF、WebP 和 BMP 导入为 `importedFileKind: "image"`。文档和阅读页数据通过 `importedImageUrl` 提供同源预览地址，预览路由按文档或分享链接的读权限返回图片。早期导入为不支持条目的图片需要重新上传原文件。
5. 工作区上传单文件、文件夹或 ZIP 时，跳过路径中以点号开头的文件及目录。工作区创建和重命名禁止以点号开头的名称。普通目录树和搜索会隐藏现有点号节点及其后代，数据库保留这些节点。
6. 单独上传、目录内上传和嵌套的 ZIP 都在原位置创建一个取自压缩包文件名的目录，目录名去掉 `.zip` 后缀。工作区保存导入结果，ZIP 本身不落为目录节点。单独导入 ZIP 时保留压缩包内部已有的 README 组织及公共外层目录折叠规则，文件夹上传保留压缩包内相对路径。
7. ZIP 中的可读文本和图片沿用文件夹导入规则。`assets/` 中的图片和正文引用的图片均生成自己的目录条目，正文中的相关图片引用仍可预览。
8. 工作区与阅读页目录仅为具有读权限和下载权限的用户返回 `importedOriginalDownloadUrl`。下载路由重新校验授权，原文件通过 `Content-Disposition: attachment` 和 `application/octet-stream` 返回。目录文件使用的权限记录不进入正文预览、编辑、检索或站点地图。

ONLYOFFICE 一等文档规则：

1. `documents.format` 区分 `markdown/docx/xlsx/pdf`，`nodes.type` 仍只表示 `folder/doc`。
   其中 `pdf` 只能由导入产生（`POST /api/spaces/:spaceId/imports` 识别 `.pdf`），不支持在空间内新建空白 PDF；ONLYOFFICE 侧按 `documentType: "pdf"`、`fileType: "pdf"` 打开，可批注与编辑，写回同样走 callback。
2. `SaveDocument` 用于 Markdown 正文。网页的 Office 编辑走 ONLYOFFICE callback 写回，自动化使用文档 API 替换或恢复源文件。
3. Office 正文落在 `file_blobs`，版本快照落在 `document_file_revisions`。
4. `VisibilityService` 按“文档可读/可写”工作，Office 与 Markdown 共用同一套权限判断。
5. 未启用 ONLYOFFICE 时，已有 `docx` 和 `xlsx` 在阅读页与分享页使用本地预览。通过阅读权限校验后，服务复用已生成的预览，或读取当前版本的源文件生成预览。独立的复制与导出权限仍然生效。
6. `npm run web:build` 和 `npm run web:build-ssr` 会在 `dist-ssr` 生成 `render-docx.cjs` 和 `convert-html-to-markdown.cjs`。发布包和容器需保留这两个文件供 Node 执行。这样未启用 ONLYOFFICE 的部署也能把上传的 Word 和 Excel 转为可读 Markdown。
5. callback 成功后会更新 `documents.version/content_version/source_blob_id`，并追加 `audit_logs` 记录。

文档历史版本规则：

1. `GET /api/docs/:docId/revisions` 只返回分页摘要，不返回 Markdown 正文，避免历史列表一次性拉取大正文。
2. `GET /api/docs/:docId/revisions/:revisionId` 返回单版本详情；Markdown revision 返回 `contentMd`，Office revision 返回文件名、MIME、大小、blob 与 contentVersion 等元数据。
3. `POST /api/docs/:docId/revisions/:revisionId/restore` 必须校验当前 `baseVersion`，版本冲突要返回明确错误码；恢复旧版本不是改写历史，而是新增当前版本和新的 revision/file revision。
4. Markdown 恢复复用保存链路的版本递增、阅读缓存清理和图片引用同步；Office 恢复复用文件版本链路，不重复写入已有 `file_blobs`。
5. revision 摘要分页必须把单来源查询限制在当前页必要候选集内；不要为了合并 Markdown / Office 两类历史而每次请求全量加载该文档全部 revision。
6. 列表、详情和恢复都必须先走 `VisibilityService` 校验当前文档读/写权限，并阻断跨文档 revision 访问。

### 6.3 管理后台（`/api/admin/*`）

中间件前置：

1. `RequireAdminSession`：仅验证登录态，用于 `/api/admin/me`、`/api/admin/profile` 与成员态空间列表。
2. `AttachAdminAuditContext`
3. `RequireAdmin` / `RequirePlatformAdmin` / `RequireSpaceManagement`：仅包住真正的高权限治理路由。

模块：

1. 管理员/后台用户信息与个人资料。
2. operation token 签发。
3. 用户治理（平台管理员）。
4. 空间治理（平台全量/空间管理员按 scope；普通登录用户仅能看到自己参与的空间列表，并且只读编辑文档入口）。
5. 分享治理（所有登录用户都能进入分享中心，普通登录用户只允许查询自己的分享记录并对自己创建的分享执行改码、延期、设永久、取消等自助操作；管理员可以查询全部并执行治理动作）。
6. 文档治理。
7. 主题治理（平台管理员）。
8. 系统配置治理（平台管理员）。
9. 审计检索（平台管理员）。
10. 手动和定时全量备份（平台管理员）。

个人资料接口补充约束：

1. `/api/admin/profile` 的查询、修改昵称、头像上传、修改密码都只要求登录态。
2. 普通登录用户的个人资料自助更新会继续写入 `audit_logs`，但审计写入对 `profile` / `profile_password` 这类自助场景放行，不再强制操作者必须是管理员。
3. 空间导入由业务服务先校验 `space_create` 能力；空间导出先校验 `space_manage`，普通登录用户仅可导出自己拥有的空间或明确可管理的空间。导入导出都会写 `space.import` / `space.export` 审计；审计 metadata 只记录 job、阶段、能力类型和文件名/大小等非敏感信息，禁止写入 token、本地私有路径或敏感配置值，失败错误若包含 token、私有目录或绝对路径必须泛化。
4. 空间导出下载只能消费一次性 `downloadToken`，并且服务端返回文件前必须校验文件仍位于导出私有目录内，扩展名只能是 `.zip`、`.plaindoc` 或 `.epub`；可导入空间交换包必须使用 `.plaindoc` 后缀。`download-token` 对已完成导出任务必须能在进程重启后基于 `admin_space_transfer_jobs.file_path/file_name/expires_at` 恢复短期下载状态，不能只依赖进程内任务表。
5. 普通登录用户在创建空间或导入完成补默认封面时，可以先创建 `space_cover_asset`；真正绑定到空间仍必须通过空间元数据更新校验，且只有纯封面绑定允许空间 owner 自助执行，审计 targetType 使用 `space_cover_binding`。
6. 除个人资料自助、空间导入/导出、封面资产创建和纯封面绑定场景外，后台审计仍按管理员身份收口，不能把这些例外扩散到其他管理接口。

空间导入导出接口补充约束：

1. 导出入口：`POST /api/admin/spaces/:spaceId/exports` 创建任务，`GET /api/admin/spaces/:spaceId/exports/:jobId/events?token=...` 订阅 SSE，`GET /api/admin/space-exports/:jobId/download?token=...` 消费一次性下载 token。
2. 导入入口：`POST /api/admin/space-imports/inspect` 上传并解析 `.plaindoc` 或 `.epub`，`POST /api/admin/space-imports/:importId/commit` 创建新空间导入任务，`GET /api/admin/space-imports/:jobId/events?token=...` 订阅 SSE。
3. 全局任务入口：`GET /api/admin/space-transfer-tasks?status=active` 查询当前 actor 的导入/导出任务，`GET /api/admin/space-transfer-tasks/:kind/:jobId` 查询单个任务，`POST /api/admin/space-transfer-tasks/:kind/:jobId/stream-token` 重新签发 SSE 订阅链接，`POST /api/admin/space-transfer-tasks/:kind/:jobId/download-token` 仅用于 `space_export` completed 任务重新签发一次性下载链接。
4. `admin_space_transfer_jobs` 是刷新恢复的持久化快照表，查询必须按当前 actor 过滤；列表查询走 `actor_user_id + status + updated_at` 索引，终态清理走 `status + expires_at`，单任务恢复走 `kind + job_id`，不要写跨 actor 的全表扫描。
5. 服务启动时需要将遗留 `queued/running` 持久化任务标记为 `failed`，避免进程重启后前端误展示仍在运行；普通页面刷新则通过全局任务接口恢复 active 任务并重新签发 stream token。
6. 导出临时文件位于服务端私有 `data/exports/admin-space`，导入 staging 位于 `data/imports/admin-space`；接口不能接受客户端传入的任意本地路径。
7. SSE token 绑定 actor、空间或导入任务、job，默认短期有效；任务完成、失败或弹层关闭后前端应关闭订阅。
8. 导入/导出 SSE 是长连接，只有带 `Accept: text/event-stream` 的真实 SSE 请求才能跳过全局 `REQUEST_TIMEOUT` 业务超时，普通 `/events` GET 仍必须保留 deadline；SSE handler 内必须清除 `HTTP_WRITE_TIMEOUT` 写截止时间，清理失败要记录 warning，同时定期发送注释型 heartbeat，心跳间隔需低于常见 10s 代理 idle timeout，当前统一使用 5s，避免大文件任务长时间无业务事件时 EventSource 被代理切断并反复重连。
9. 导出任务已 completed 后才订阅 SSE 时，服务端初始 `completed` 事件要重新签发一次性下载 token，不能重放旧明文 token，也不能只返回文件名。
10. 导入/导出任务处于 `queued` 或 `running` 时不能因为 SSE stream token 过期而被清理；清理循环只处理终态任务和过期 staging，避免长任务完成事件、下载 token 或回滚状态丢失。
11. 导入落地创建文档时必须显式使用默认主题 `default`；导入失败后如果回滚新空间也失败，任务仍保留 `restore` 主阶段和原始错误，并附带回滚错误供排查。
12. 导入 Office 源文件时不能依赖内容嗅探决定 MIME；`docx` 固定写入 `application/vnd.openxmlformats-officedocument.wordprocessingml.document`，`xlsx` 固定写入 `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`，避免 ZIP 容器被误存为 `application/zip`。
13. 服务端必须兜底规范化导出选项：`source_zip` 强制包含附件和 Office 源文件，`epub` 强制包含 Office 源文件用于渲染但不导出普通附件。
14. `.plaindoc` 交换包如果包含空间封面，导入时必须校验封面文件存在、`source` 只能是空值/`user_upload`/`system_generated`，恢复封面资产并绑定新空间；没有封面时由前端导入完成后复用创建空间的浏览器默认封面生成逻辑补齐。
15. 导入封面对象写入本地 `uploads/space-covers` 后，如果封面资产持久化或新空间创建失败，必须清理已写入的封面对象；若封面资产已落库但新空间创建失败，还必须删除该封面资产记录，避免孤儿文件和孤儿元数据。EPUB `cover-image` 导入必须复用现有空间封面处理链路，统一归一化为 WebP 资产，不能把 PNG/JPEG/GIF 原样写入 `space_cover_assets`。
16. `POST /api/admin/space-imports/inspect` 必须在 `FormFile` 或 `ParseMultipartForm` 前用 `http.MaxBytesReader` 限制请求体，避免超大 multipart 在进入 service 体积校验前消耗临时磁盘或 IO；handler 上限要与 `service.MaxAdminSpaceImportUploadBytes` 保持一致，并预留 multipart 元数据开销。
17. EPUB 导入永远创建新空间，权限按 `space_create` 能力校验，不要求用户已管理某个空间；inspect 结果需要返回 `packageType=epub`、作者、出版日期、章节数、目录层级、图片数和 warnings。
18. EPUB 解析必须限制 entry 数、单 entry、总解压量和目录深度；OPF/spine/章节缺失才失败，单个图片本地化失败应降级为 warning 或 alt 文本，不中断整本导入。
19. EPUB 章节处理顺序必须是 HTML 清洗、内部链接重写、图片本地化、HTML 转 Markdown，再写入 `documents.content_md` 和首版 `document_revisions.content_md`；导入失败必须回滚已创建空间、节点、文档和临时资源。

后台壳页的能力摘要由 `/api/admin/me` 返回，前端据此区分：

1. 仅个人信息 + 我的分享 + 自助分享操作视图。
2. 个人信息 + 我的分享 + 自助分享操作 + 成员态空间管理视图。
3. 完整后台治理视图。

### 6.3.1 全量备份

- 平台管理员可通过 `GET /api/admin/backup` 查看配置、下次执行时间和最近一次结果。保存配置使用 `PUT /api/admin/backup`，手动启动使用 `POST /api/admin/backup/run`。两个写接口分别要求 `backup.update` 和 `backup.run` 的 operation token，`targetType` 和 `targetId` 均为 `backup`。操作与审计在同一数据库事务提交。
- `system_configs` 的 `backup` 记录存储每日时间（`HH:MM`）、IANA 时区、一个运行目标、下次执行时间和最近一次状态。定时任务默认关闭，初始时间为 `Asia/Shanghai` 的 `03:00`。走到夏令时跳过的时刻时使用当天随后第一个可用分钟，重复时刻使用第一次。服务每 15 秒检查是否到期，停机期间错过的计划恢复后合并执行一次。手动执行可以在定时关闭时运行。
- 配置和凭据热更新。相同渠道留空凭据会保留原值，切换渠道时使用新渠道的凭据。访问密钥或 Session Token 使用由 `JWT_SECRET` 派生的专用密钥进行 AES-GCM 加密。API 只返回凭据配置状态，通用系统配置接口不返回备份记录。更换 `JWT_SECRET` 后需重新保存备份凭据。
- 手动与定时任务共用数据库版本和续租机制。同一数据库上的实例只允许一个全量备份在运行。最近执行任务展示运行中、成功或失败及远端文件名，失败后保留错误信息供管理员排查。运行超时为 12 小时。
- 每次生成一个 ZIP，包含 `manifest.json`、应用数据库快照和 `uploads/` 内的本地文件，例如附件、Office 源文件、头像和封面。数据库收录工作区、文档历次修订、权限、分享、用户和平台配置。文件实体关联的 OSS/R2 对象通过图床存储官方 HTTPS 端点回源并收录到 `remote/<provider>/`。归档时校验已记录的文件大小和摘要，引用文件缺失时任务失败。派生的 Bleve 索引和独立目录中的渲染缓存可以在恢复后重建。
- SQLite 使用在线快照 `database.sqlite`。MySQL 导出 InnoDB 一致性快照 `database.sql`。PostgreSQL 通过 `pg_dump` 生成共享同一事务快照的 `database.dump`，连接需指向可导出快照的同一主库。镜像包含 Debian 的 `postgresql-client`，主机部署需确保 `PATH` 上有版本不低于服务端的 `pg_dump`。连接较新的远端 PostgreSQL 时也需为镜像提供匹配的客户端。
- OSS 和 COS 使用地域、存储桶、可选对象前缀和访问密钥，支持分片上传。COS 存储桶名需包含 APPID 后缀。城通网盘使用「开放接口登录密钥管理」签发的 Session Token 和文件夹 ID，留空使用账户根目录。存储桶使用私有权限，网盘使用未共享的目录。备份文件包含敏感实例数据，上传任务不创建分享链接，也不做远端过期删除。 [OSS Go SDK](https://help.aliyun.com/zh/oss/developer-reference/go-sdk-v1/)、[COS S3 兼容接口](https://cloud.tencent.com/document/product/436/37421)、[城通网盘开放接口](https://openapi.ctfile.com/)
- 手工恢复时，按 `manifest.json` 选取数据库快照。使用 SQLite 快照文件替换离线数据库，或向空目标库导入 MySQL SQL、用 `pg_restore --no-owner --no-privileges` 恢复 PostgreSQL。将 `uploads/` 还原到项目上传目录，将远端对象按供应商和原对象键还原到对应源存储，并以单独保管的服务配置和原 `JWT_SECRET` 启动实例。
- 回归测试覆盖 SQLite 文件与数据快照、文件缺失与校验失败、计划补跑和执行互斥、后台权限、凭据脱敏及三个渠道的模拟 HTTP 上传。上线时通过一次手动备份检查真实账户的上传权限、限额和归档内容。

### 6.4 页面与静态资源

1. `GET /`、`GET /explore/:categoryId`（Go Template SSR）
2. `GET /r/:spaceId` 跳转到首篇可读文档。空空间向有创建权限的用户提供新建文档入口。
   - `GET /r/:spaceId/:docId` 渲染指定文档的阅读 SSR，空间导航根据登录用户参与的空间生成。匿名访客可以在当前空间的文档之间切换。
   - `GET /space-covers/:spaceId` 按空间名称生成 SVG 标题封面。该接口沿用空间可见性校验，响应禁止缓存。
3. `GET /uploads/*path`
4. `/login`、`/register`、`/editor`、`/editor/*`、`/admin/*`（SPA 托管）

---

## 7. 阅读页 SSR（Go 子进程）深度说明

### 7.1 运行模型

1. `reader_page_handler` 聚合 payload 并鉴权。
2. 调用 `Dispatcher.Render` 分发到 WorkerPool。
3. Worker 通过 JSONL 协议返回 `RenderResponse`。
4. 渲染失败时走降级页，避免全链路 500。

关键代码：

1. 协议定义：`apps/server/internal/ssr/protocol/messages.go`
2. 单进程管理：`apps/server/internal/ssr/worker/process.go`
3. 进程池：`apps/server/internal/ssr/pool/pool.go`
4. 分发器：`apps/server/internal/ssr/pool/dispatcher.go`
5. 页面调用与降级：`apps/server/internal/server/handler/reader_page.go`

### 7.2 SSR 核心配置逐项含义

| 配置项 | 含义 | 生效代码 | 失败行为 |
| --- | --- | --- | --- |
| `SSR_WORKER_ENABLED` | 开关；关闭时不启动 worker 池 | `main.go` | 阅读页走无 worker 分支（降级页面）。 |
| `SSR_WORKER_EXEC` | Node 可执行命令；Node runtime 会以 `node --no-opt worker-entry.js` 形式启动 | `validateSSRWorkerRuntime` + `exec.Command` | 启动前失败并退出。 |
| `SSR_WORKER_ENTRY` | worker 入口 JS 文件 | `validateSSRWorkerRuntime` + `exec.Command` | 文件不存在/是目录会启动失败。 |
| `SSR_WORKER_COUNT` | 常驻子进程数 | `pool.Start` | 非法值在 `Validate()` 即拒绝。 |
| `SSR_RENDER_TIMEOUT` | 单次渲染超时（也写入 `deadlineMs`） | `worker.Process.Render` | 超时杀进程并返回错误，页面降级。 |
| `SSR_WORKER_START_TIMEOUT` | worker 启动+握手超时 | `context.WithTimeout` in `main.go` | 启动失败并退出。 |
| `SSR_WORKER_MAX_PAYLOAD_BYTES` | 请求 payload 上限 | `Render()` | 超限直接报错，不发请求。 |
| `SSR_WORKER_MAX_RESPONSE_BYTES` | 响应 payload 上限 | `stdioCodec.ReadJSON()` | 超限杀掉异常 worker 并让阅读页降级，防止单次 SSR 输出失控。 |
| `SSR_PROTOCOL_VERSION` | 握手与请求版本号 | `performHandshakeLocked` + request version | 版本不匹配，worker 握手失败。 |

### 7.3 路径与产物要求

1. Worker 构建产物默认在 `apps/web/dist-ssr/worker-entry.js`。
2. `SSR_WORKER_ENTRY` 支持相对路径；相对路径相对于服务启动工作目录解析。
3. 推荐在开发脚本中使用绝对路径（`Makefile` 的 `server-dev-ssr` 已这样处理）。

### 7.4 缓存与可用性

1. 阅读渲染缓存实现：`apps/server/internal/pkg/rendercache/rendercache.go`。
2. 失败策略：`pool.Render` 对“worker 不可用错误”先尝试一次重启再重试。
3. `reader_page_handler` 里有 fallback HTML，避免读页面完全不可用。

### 7.4.1 大正文阅读

1. 阅读页权限查询只读取元数据，正文在权限检查后由阅读视图读取一次。普通文档和分享继续校验可见性、阅读权限与查看密码。
2. 正文达到 128 KiB 时，标准 Markdown/GFM 和导入的纯文本由 Go 渲染完整正文，只将页面外壳与最多 120 项大纲发送给 Worker。代码块保留复制入口。包含公式、Mermaid、原生 HTML 或应用专用 Markdown 标记的正文继续走既有插件链，并受原 Worker 上限约束。此策略仅用于网页阅读和分享。
3. 客户端接受 gzip 时，大正文的完整阅读 HTML 以 gzip 返回。阅读缓存按正文、页面元数据及传输编码区分，并继续受总量与单条大小约束。权限和密码在每次请求中检查，缓存仅用于服务端渲染结果。
4. 大正文的页面状态省略 Markdown 原文。用户主动导出 Markdown 时，现有阅读或分享的 `POST .../export-access?format=markdown` 会在重新校验权限和密码后返回 `data.contentMd`。请求可附带页面的 `contentVersion`，版本变化时返回 409，提示刷新后再导出。其他导出和权限检查继续使用原有响应。
5. 缓存填充遇到富文本时交回原 SSR 链路，Worker 不可用时返回基础阅读页。基础阅读页只用于本次响应，后续请求仍可重新渲染。缓存启用时的回归覆盖原始和 gzip 响应。

### 7.5 EPUB 导出复用 SSR 的边界

1. EPUB Markdown 章节必须通过阅读页 SSR Worker 渲染，后端提取 `#plaindoc-preview-body` 写入 EPUB。
2. SSR renderer 未注入或单次渲染失败时，EPUB 导出任务应失败；禁止使用 Go Markdown fallback 静默生成与阅读页不一致的章节。
3. EPUB 章节应尽量保持阅读页/分享页正文效果一致，但必须移除代码块复制按钮等浏览器交互控件，保留 `<pre><code>` 内容本身。
4. EPUB 目录必须按空间 `tree` 递归生成，文档节点下的子文档也要导出，并通过 `go-epub.AddSubSection` 保留上下级目录。
5. `router.go` 仅在 `readerSSRDispatcher` 可用时向 `AdminSpaceExportService` 注入 `AdminSpaceExportSSRReaderHTMLRenderer`。
6. EPUB 图片资源只允许 `data:image/*` 与 `/uploads/*` 这类可信来源；写入 EPUB 前必须先落到服务端私有临时目录，再交给 `go-epub.AddImage`，任意远程 URL 或本机路径必须降级为 alt 文本。
7. EPUB 下载文件名必须优先使用空间名，服务端需清理 `/\:*?"<>|` 和控制字符等路径非法字符；空间名为空时再回退到 `spaceID`。
8. EPUB 导出渲染阶段必须按已完成章节数发布 `epub_documents` 进度事件，55%-90% 区间按“已渲染章节数 / 总章节数”推进，避免大文件导出长期停在固定进度。
9. `.plaindoc` 交换包中的空间封面在 EPUB 导出时也必须写入 EPUB 标准封面：先从 manifest cover payload 生成本地临时图片，再通过 `go-epub.AddImage` + `SetCover` 生成 `cover.xhtml`、`meta name="cover"` 和 `properties="cover-image"`。

---

## 8. 数据模型与迁移（逐表说明）

### 8.1 Schema 真正来源

1. 迁移脚本是结构真值来源：
   - `apps/server/internal/storage/migrations/sqlite/*.sql`
   - `apps/server/internal/storage/migrations/mysql/*.sql`
   - `apps/server/internal/storage/migrations/postgres/*.sql`
2. GORM 模型用于代码映射：`apps/server/internal/storage/models/*.go`。
3. PostgreSQL 迁移执行器已支持 `DO $$...$$` 这类 dollar-quoted block，可用于幂等约束检查与复杂 DDL 编排；编写这类脚本时仍需保证三套迁移一致，并补回归测试。

当前迁移版本到 `0047_document_api_key_scopes`。

### 8.2 业务主链表

| 表名 | 用途 | 关键字段 | 主要读写链路 |
| --- | --- | --- | --- |
| `users` | 用户主体与状态 | `user_id`、`email`、`password_hash`、`status` | AuthService、AdminUserService |
| `user_sessions` | refresh 会话状态与轮换 | `session_id`、`refresh_token_hash`、`expires_at`、`revoked_at` | AuthService（login/refresh/logout） |
| `document_api_keys` | 个人文档写入密钥与最近使用时间 | `api_key_id`、`user_id`、`token_hash`、`can_create`、`can_update`、`mfa_generation` | DocumentAPIKeyService |
| `user_identities` | 外部身份映射（LDAP 等） | `provider_id`、`external_id`、`login_name` | LDAP provider、Auth 映射逻辑 |
| `spaces` | 空间元数据与治理状态 | `space_id`、`owner_user_id`、`visibility`、`status`、`category_id` | Workspace、AdminSpace、Home/Reader |
| `space_members` | 空间成员与角色 | `space_id`、`user_id`、`role` | Workspace、AdminSpace |
| `space_categories` | 空间分类实体 | `category_id`、`name`、`is_default` | AdminSpace、HomeService |
| `space_cover_assets` | 空间封面资产元信息 | `asset_id`、`object_key/url`、`source`、`normalized` | AdminSpace 封面上传/生成 |
| `nodes` | 目录树节点（目录/文档） | `node_id`、`space_id`、`parent_node_id`、`type`、`sort` | Workspace（树、拖拽、删除） |
| `documents` | 文档正文与状态 | `document_id`、`node_id`、`content_md`、`version`、`visibility`、`status` | Workspace、Reader、AdminDocument |
| `document_revisions` | 文档修订历史 | `document_revision_id`、`document_id`、`version`、`base_version` | Workspace 保存历史 |
| `node_permissions` | 节点级授权（ACL） | `node_id`、`user_id`、`role` | 权限求值与治理链路 |
| `document_permissions` | 文档级授权（覆盖/补充） | `document_id`、`user_id`、`role` | 权限求值与治理链路 |
| `themes` | 文档主题库 | `theme_id`、`is_builtin`、`is_enabled` | Theme API、AdminTheme |

补充：默认分类常量在 `models/space_category.go`：

1. `DefaultSpaceCategoryID = 01jmf4v2x7m7f1m6qv5kh0t2mn`
2. `DefaultSpaceCategoryName = 未分类`

### 8.3 后台治理与系统表

| 表名 | 用途 | 关键字段 | 主要读写链路 |
| --- | --- | --- | --- |
| `user_admin_roles` | 管理员角色绑定 | `user_id`、`role` | AdminAccessService |
| `space_admin_scopes` | 空间管理员管理范围 | `user_id`、`space_id` | AdminAccessService |
| `system_configs` | 系统配置中心（JSON + version） | `config_key`、`config_value_json`、`version` | AdminSystemConfigService、各配置消费者 |
| `audit_logs` | 后台审计轨迹 | `actor_user_id`、`action`、`target_type/id`、`request_id` | AdminAuditService |

### 8.4 状态与枚举（模型常量）

定义文件：`apps/server/internal/storage/models/types.go`

1. `Role`: `owner/collaborator/reader`
2. `NodeType`: `folder/doc`
3. `Visibility`: `public/authenticated/member`
4. `AdminRole`: `platform_admin/space_admin`
5. `EntityStatus`: `active/banned/deleted`

---

## 9. 本地开发、测试、构建、打包

优先使用根目录 `Makefile`：

1. `make server-dev`
2. `make server-dev-ssr`
3. `make test-server`
4. `make server-build`
5. `make build`
6. `make package`

最小回归：

1. `cd apps/server && go test ./... -count=1`
2. `npm run web:build`

高风险改动追加回归（按需执行）：

1. 后台权限/operation token/审计链路：`cd apps/server && go test ./internal/server -run TestRouter_Admin -count=1`
2. 迁移与数据库兼容：`cd apps/server && go test ./internal/storage/... -count=1`
3. 阅读页 SSR 改动：手工验证 `/r/:spaceId/:docId` 正常渲染、无权限分流、SSR 失败降级链路

发布产物：

1. `release/bugodoc-server-linux-amd64`
2. `release/bugodoc-server-linux-amd64-<version>.tar.gz`
3. `release/bugodoc-web-<version>.tar.gz`
4. `release/checksums-<version>.txt`

### GitHub Actions 自动发布

发布任务在 GitHub 托管的 `ubuntu-latest` 上运行。检出、构建环境和 Docker 发布所用的 JavaScript Action 均原生使用 Node.js 24。

向 `master` 推送提交时会触发 Release 工作流。手动推送标签，或在 Actions 中选择 `master` 运行 Release，也可以发起打包。

自动标签使用 `vYYYY.MM.DD-<12 位提交 SHA>`，同一提交重跑沿用同一标签。构建成功后，工作流创建标签并发布 GitHub Release。附件包含 Linux amd64 后端、前后端整合包、前端及 SSR 压缩包、构建信息和 SHA-256 校验文件。在下载目录使用 `sha256sum -c checksums-<version>.txt` 校验文件。

发布说明逐条列出当前提交与前一个祖先标签之间的 Git 提交。首次发布优先使用本次推送前的提交作为基准，缺少基准时列出最近 50 条，并附上完整历史链接。构建失败时可在 Actions 中重跑。已发布的同名 Release 会被复用。

配置 `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN` 后，工作流还会推送对应版本的 Docker 镜像。可用 `DOCKERHUB_REPOSITORY` 指定镜像仓库。手动推送以 `v` 开头的标签时，同时更新镜像的 `latest`。

Docker 镜像内的可执行文件为 `/app/bugodoc-server`。从旧版升级时可沿用 `DB_DSN`、Compose 数据卷和空间交换包。Go 模块路径继续使用 `github.com/lifei6671/plaindoc/apps/server`。

---

## 10. 安全与权限基线

1. 权限必须后端强校验，前端只做可见性优化。
   - 例外是后台壳页的“可进入性”：`/api/admin/me`、`/api/admin/profile` 只要求登录态，具体菜单/按钮再按能力视图收口。
2. `platform_admin` 与 `space_admin` 边界不可互相穿透。
3. 封禁/删除/配置变更等高风险写操作必须走 operation token。
4. 审计必须覆盖关键后台写操作。
5. 生产必须替换 `JWT_SECRET` 与关键环境变量。
6. LDAP 优先使用 `ldaps/starttls`；`plain` 仅建议在受控内网环境下使用。

### 10.1 空间自助协作

- 登录用户可调用 `POST /api/spaces` 创建仅成员可见的空间。示例 Markdown 文档、初始修订和空间在同一事务中创建，响应带有 `exampleDocumentId`。首页弹窗通过 `POST /spaces` 提交表单，成功后在当前标签页打开示例文档。登录用户可在有空间写权限时通过 `POST /api/spaces/:spaceId/nodes` 添加多篇文档。`GET /api/my-spaces` 返回本人拥有或加入的空间及编辑和管理能力。 创建成功后跳转到示例文档的阅读 URL。阅读 SSR 根据现有文档写权限生成可选的 editUrl。
- 新建空间的示例文档正文以「欢迎使用 bugodoc」开头。
- 空间所有者可通过 `PATCH /api/spaces/:spaceId` 改名，通过 `GET /api/spaces/:spaceId/members` 查看成员，通过 `PUT /api/spaces/:spaceId/members` 按注册邮箱添加成员或更新角色，通过 `DELETE /api/spaces/:spaceId/members/:userId` 移除成员。
- 单文档权限新增 `read_no_copy` 和 `edit_no_copy`，旧授权默认允许复制。复制限制覆盖阅读页、Markdown 编辑器的剪贴板操作和代码按钮，Office iframe 通过 ONLYOFFICE 的 copy 权限配置。复制与导出分别配置。
- 文档成员权限请求可单独提交 `exportDenied`。未设置时允许导出，继承空间角色的成员也可单独禁用导出。阅读页和分享页的 Markdown/PDF 按钮执行前调用导出权限接口（`POST` 记录成功发起的导出，`GET` 仅检查权限）。Office 原文件链接签发和使用时会校验导出权限，ONLYOFFICE 配置同步禁用下载和打印。批量空间导出也会检查操作者对空间内文档的导出限制。
- `document_activity` 复用审计记录与保留周期。后台 `GET /api/admin/documents/:documentId/activity` 按文档管理权限汇总四项数据。打开为正文 API 读取与阅读、分享页访问的合计，查看仅计阅读、分享页的成功响应。旧版混合的 `read` 记录只计入打开，独立查看记录自本版开始。编辑按成功保存或恢复的版本计数。下载按用户在阅读、分享页成功发起 Markdown/PDF 导出或获取 Office 原文件计数。成功的匿名访问和导出以空操作者记录。复制仅记录登录用户的产品内剪贴板事件。
- 成员列表传入 `documentId` 可查看该文档的权限配置。空间所有者可通过 `PUT /api/docs/:docId/permissions/:userId` 设置 `access` 为 `inherit`、`read`、`edit` 或 `denied`。单篇编辑授权要求用户仍在空间内。目录结构操作仍需空间写权限。
- `denied` 限制对应的登录账号，覆盖该账号在阅读、搜索、编辑和已有分享链接中的访问。平台管理员可在站内查看所有正常状态的空间、文件夹和文档，包括成员可见和对该管理员拒绝访问的文档。编辑、复制、导出和分享仍按各自的授权校验。匿名访问继续由空间及文档的可见性和分享设置决定。数据库迁移 0035 为现有文档权限表增加拒绝标记。
- 平台管理员在首页和分类页可浏览所有正常空间，包括只有文件夹或暂无文档的空间。封禁和已删除记录仍可在后台按状态查询。空间管理员与普通成员沿用各自的访问范围。
- `TestRouter_WorkspaceCollaboration` 使用 SQLite 覆盖注册、邀请、授权、撤销、编辑及检索。`TestRouter_HomeCreateSpaceStartsWithExampleDocument` 验证首页表单提交、示例文档与初始修订。MySQL 和 PostgreSQL 部署也需运行迁移 0035。

---

## 11. 高频坑与排障

1. `go.mod` 不在仓库根：应在 `apps/server` 下执行 `go run ./cmd/server`。
2. SQLite 时间扫描异常：避免 `SELECT *` 直接扫 `time.Time`。
3. JWT TTL 单位误用：`time.Duration(1)` 是 1ns。
4. `.env` 未生效：检查启动 cwd 与“系统环境优先”规则。
5. SSR worker 启动失败：先查 `SSR_WORKER_EXEC`、`SSR_WORKER_ENTRY`、`SSR_PROTOCOL_VERSION`；大空间导出若出现 Node/V8 `Fatal error`，确认启动日志中的 args 包含 `--no-opt`。
6. `webp` 构建错误：后端构建需 `CGO_ENABLED=1`。
7. operation token 校验失败：核对 actor/operation/target 是否一致，token 是否已消费。

---

## 12. 待继续推进

1. 阅读页 SSR M6/M7（一致性自动化、性能与发布加固）未完全收口。
2. LDAP Phase 6（灰度、监控、回滚演练）待完成。
3. 后续文档维护只更新本文件，不再新增并行“后端主文档”。

---

## 13. 全文检索可行性方案（M0-M9 对齐，适配当前项目）

站内全文检索默认启用。首页与阅读页通过 `GET /search?q=关键词` 搜索用户可阅读的文档标题和正文，支持分页和命中摘要。

分词抽象与自定义词典专题见：`docs/FULLTEXT_SEARCH_ANALYZER_DESIGN.md`。

### 13.1 运行方式

1. 缺少 `system_configs.search` 配置时，使用内置数据库引擎搜索 Markdown 和导入的纯文本文档。该引擎直接读取当前数据，已有内容和已保存的修改可立即参与搜索。
2. 已保存的引擎配置和开关继续生效。管理员可通过「系统配置 → 全文检索」调整设置。
3. 配置 Bleve 时，成功完成本地 HTML 渲染的 Word 和 Excel 也可参与站内检索。文件夹通过目录浏览。

### 13.2 L1/L2 范围定义（产品边界）

| 层级 | 本项目建议能力 |
| --- | --- |
| L1（首期必须） | `q` 关键词、`space_id` 过滤、权限过滤、分页、排序（`relevance` / `updated_at_desc`）、返回 `doc_id + score`（snippet 可选） |
| L2（增强） | 高亮、typo、同义词、facets、复杂排序、多字段权重可配 |

站内搜索默认跨空间。内部调用可以传入 `space_id` 将结果限制在指定空间。基于向量的语义检索属于后续范围。

### 13.3 权限模型映射（检索统一口径）

```mermaid
flowchart TD
  A[请求进入搜索接口] --> B{是否有登录态 viewerUserID}
  B -- 否 --> C[actor=anonymous]
  B -- 是 --> D[actor=logged-in]

  C --> E[SearchQueryService.Search]
  D --> E

  E --> F[加载 search 配置与 analyzer]
  F --> G[分词/归一化 query]
  G --> H{是否指定 space_id}
  H -- 是 --> I[scope_space_ids = [space_id]]
  H -- 否 --> J[从仓储解析可见空间 scope_space_ids]
  J --> K{scope 为空?}
  K -- 是 --> Z[直接返回空结果]
  K -- 否 --> L[继续]

  I --> M{有 space_id 且已登录?}
  L --> M
  M -- 是 --> N[解析该空间 user_role_level]
  M -- 否 --> O[user_role_level = 0]

  N --> P[构建 SearchRequest]
  O --> P

  P --> Q{Provider}
  Q -- Bleve --> R[倒排召回候选]
  Q -- Database --> S[SQL召回候选]

  R --> T[硬过滤: scope + visibility_scope + min_role + 状态]
  S --> U[硬过滤: scope + visibility_scope + min_role + 状态]

  T --> V[分页]
  U --> V
  V --> W[返回命中]

```
当前项目内容权限核心来自：

1. `spaces.visibility` 与 `documents.visibility`（`public/authenticated/member`）。
2. 空间成员角色：`owner/collaborator/reader`（见 `space_members.role`、`models.Role`）。
3. 搜索使用与阅读页一致的可见范围，包括拥有者、空间成员及已授权范围的空间管理员，并逐篇校验文档的拒绝访问设置。
4. 平台管理员搜索范围覆盖所有正常空间内可检索的文档。检索使用数据库中的当前空间和文档状态执行权限校验，索引内容变更可以异步同步。

为兼容检索过滤，定义 `role_level`（内容访问角色）：

1. `reader=1`
2. `collaborator=2`（对应通用方案的 Editor）
3. `owner=3`（对应通用方案的 Admin）

可见性等级定义：

1. `public=1`
2. `authenticated=2`
3. `member=3`

文档实际可见等级：

1. `effective_visibility = max(space_visibility, document_visibility)`（取更严格一侧）。

检索先按空间与文档可见性生成候选结果。登录账号的候选范围包含匿名可见文档，再从结果中排除该账号被明确禁止访问的文档。

空间可见性矩阵：

| 空间可见性 | 未登录 | 已登录非成员 | 已登录成员（owner/collaborator/reader） |
| --- | --- | --- | --- |
| `public` | 是 | 是 | 是 |
| `authenticated` | 否 | 是 | 是 |
| `member` | 否 | 否 | 是 |

空间/文档组合矩阵（检索是否可见）：

1. 该矩阵对“单空间检索”和“跨空间聚合检索”都成立；跨空间场景按每条文档所属空间独立判定。

| 空间可见性 | 文档可见性 | 未登录 | 已登录非成员 | 已登录成员（该空间） |
| --- | --- | --- | --- | --- |
| `public` | `public` | 是 | 是 | 是 |
| `public` | `authenticated` | 否 | 是 | 是 |
| `public` | `member` | 否 | 否 | 是 |
| `authenticated` | `public` | 否 | 是 | 是 |
| `authenticated` | `authenticated` | 否 | 是 | 是 |
| `authenticated` | `member` | 否 | 否 | 是 |
| `member` | `public` | 否 | 否 | 是 |
| `member` | `authenticated` | 否 | 否 | 是 |
| `member` | `member` | 否 | 否 | 是 |

索引/查询映射建议：

1. 保留 `visibility_scope`（`public/authenticated/member`）与 `min_role`，分别表达“登录态门槛”和“成员角色门槛”。
2. 查询过滤始终包含“空间/文档状态有效（非 `deleted/banned`）”。
3. `visibility_scope=member` 时再校验 `role_level >= min_role`。

> 说明：现阶段 `member` 下默认 `min_role=1`；后续若启用 `node_permissions/document_permissions` 细粒度策略，再提升 `min_role` 或扩展 `acl_hash/allow_list`。

### 13.4 统一索引文档与查询模型

**IndexRecord（L1）建议字段**

1. `space_id`
2. `doc_id`
3. `node_id`
4. `title`
5. `body`（必须为 Markdown 清洗后的纯文本：去除代码块、公式、mermaid 与 Markdown 语法，不允许直接使用 `content_md` 原文）
6. `visibility_scope`（`public/authenticated/member`）
7. `min_role`（`1/2/3`，首期多数为 `1`）
8. `updated_at_unix`（排序统一字段）
9. `is_deleted`
10. `space_status` / `doc_status`（可选冗余字段，便于过滤）

**SearchRequest（L1）**

1. `space_id`
2. `actor_user_id`
3. `is_authenticated`
4. `user_role_level`（在该空间内计算）
5. `q`
6. `page` / `page_size`
7. `sort`（`relevance|updated_at_desc`）
8. `need_highlight`（L1 可忽略实现但保留协议位）

**SearchResponse（L1）**

1. `total`
2. `hits[]`：`doc_id`、`score`、`snippet?`

### 13.5 Provider 抽象（可插拔框架）

`apps/server/internal/search/provider` 抽象层，契约如下（伪接口）：

1. `Health(ctx) error`
2. `Verify(ctx, cfg) error`
3. `EnsureSchema(ctx) error`
4. `Upsert(ctx, []IndexRecord) error`
5. `Delete(ctx, []docID) error`
6. `PurgeBySpace(ctx, spaceID) error`
7. `Search(ctx, SearchRequest) (SearchResponse, error)`
8. `Capabilities() ProviderCapabilities`

`ProviderCapabilities` 建议包含：

1. `supports_highlight`
2. `supports_sort_updated_at`
3. `supports_typo`
4. `supports_facets`

后台 UI（系统配置/搜索管理）基于 capability 控制开关可见性与禁用状态。

### 13.6 Provider 注册与配置治理（复用现有 system_configs）

现有 `system_configs` + `AdminSystemConfigService` 已具备版本控制、校验、审计、operation token 保护，建议新增配置键：

1. `search`

`search` 配置建议结构：

1. `enabled` 控制全文检索入口和查询，默认开启。
2. `activeProvider` 可选 `database` 或 `bleve`，默认使用数据库。配置也接受预留的 `meili` 和 `typesense` 名称。
3. `fallbackPolicy` 可设为 `degrade_to_database` 或 `return_error`。
4. `analysis` 配置分词器，默认使用 `simple`。

说明：`database` provider 为数据库 `LIKE` 方案，仅支持简单搜索（不提供倒排索引与高级相关性排序）。

状态机建议单独落表（避免高频进度更新冲突 `system_configs.version`）：

1. `configured -> verified -> building -> ready -> active`
2. 异常分支：`failed` / `degraded`

### 13.7 内置 Bleve 方案（首选）

首期采用 **单索引 + 字段过滤**（A 方案）：

1. 索引数量可控，复杂度低，便于先上线。
2. 使用 `space_id` + `visibility_scope` + `min_role` 过滤避免跨空间泄露。
3. 通过 `updated_at_unix` 支持统一排序。

索引目录建议：

1. 默认：`/app/data/search/bleve`（容器）/ `./data/search/bleve`（本地）
2. 新增配置项：`SEARCH_BLEVE_DIR`（可选）

重建策略：

1. 全量：按空间分页扫描 `documents + nodes + spaces` 流式 upsert。
2. 增量：消费索引任务表（见 13.9）。
3. 损坏恢复：`Health/Verify` 失败时标记 `failed`，允许后台一键重建。

### 13.8 外部 Provider（Meilisearch / Typesense）统一要求

字段与过滤语义统一：

1. 必须支持：`space_id = X`
2. 必须支持可见性过滤：`visibility_scope + min_role + is_authenticated`
3. 统一排序字段：`updated_at_unix`
4. 全文字段：`title/body`

外部引擎不可用策略（可配置）：

1. `error`：直接返回明确错误（可观测、可预期）
2. `degrade_to_bleve`：当且仅当 Bleve `ready` 时降级读取

### 13.9 索引任务系统（Outbox/Job）

当前项目没有通用任务队列，建议新增专用表 `search_index_jobs`：

1. `job_id`
2. `provider`
3. `job_type`：`upsert/delete/purge_space/rebuild`
4. `dedupe_key`
5. `payload_json`
6. `status`：`pending/running/success/failed`
7. `retry_count`
8. `next_run_at`
9. `last_error`
10. `created_at/updated_at`

幂等与去重规则：

1. 同 provider + 同 doc 的连续 `upsert` 合并为最后一次。
2. `delete` 优先级高于 `upsert`（删后不回写）。
3. `purge_space` 会吞并该空间尚未执行的 doc 粒度任务。

Worker 建议复用 `main.go` 现有后台循环模式（参考 `runDataRetentionCleanupLoop`）：

1. 启动独立 `runSearchIndexLoop(...)`
2. 按 `next_run_at` 拉取任务
3. 失败指数退避
4. 记录结构化日志并更新 provider 状态

### 13.10 索引更新事件范围（与现有代码映射）

应触发索引更新的动作：

1. 文档创建/保存：`workspaceHandler.CreateNode`（doc）与 `SaveDocument`
2. 文档可见性变更：`accessHandler.UpdateDocumentVisibility`
3. 文档删除/空间删除：`workspaceHandler.DeleteNode`、`adminDocumentHandler.DeleteDocument`、`adminSpaceHandler.DeleteSpace`
4. 空间可见性变更：`accessHandler.UpdateSpaceVisibility`（建议触发 `purge_space + rebuild_space`）
5. 文档/空间状态治理（封禁/删除/恢复）：后台对应 handler/service

明确不触发：

1. 用户角色变更本身不触发重建；查询时按实时角色计算过滤参数即可生效。

### 13.11 读写路径与切换状态机

切换必须遵循：

1. 配置（configured）
2. 校验（verified）
3. 全量构建（building）
4. 就绪（ready）
5. 切 active（active）

禁止“改配置立即切流量”。

切换期间策略：

1. 读路径：仅 active provider 对外；候选 provider 仅内部验证。
2. 写路径：building/ready 阶段建议双写（active + target），窗口可配置。
3. 回滚：一键切回 previous active，并保留失败原因审计。

### 13.12 API 与后台操作建议

已提供的用户入口为 `GET /search?q=&page=&pageSize=`。以下单空间 JSON API 属于后续接口方案。

1. `GET /api/spaces/:spaceId/search?q=&page=&pageSize=&sort=`

后台治理 API：

1. `GET /api/admin/search/status`
2. `POST /api/admin/search/providers/:provider/verify`
3. `POST /api/admin/search/providers/:provider/rebuild`
4. `POST /api/admin/search/providers/:provider/activate`
5. `POST /api/admin/search/providers/:provider/rollback`

高风险操作（activate/rollback）建议叠加 `RequireAdminOperationToken`，并记录 `AdminAuditModuleSystemConfig` 审计明细。

### 13.13 安全验收清单（必须通过）

1. Reader（1）不能检索到 `min_role > 1` 的成员内容。
2. Collaborator（2）不能检索到 `min_role = 3` 内容。
3. 空间拥有者和平台管理员可按既有授权查看各自范围内的可检索文档。
4. 跨空间搜索可同时命中多个可读空间，并过滤私有空间和被明确拒绝访问的文档。
5. 在返回标题及正文摘要之前，按数据库当前权限和状态校验检索候选，防止索引延迟泄露已撤回访问权的内容。

### 13.14 可观测性与运维（按现阶段能力）

当前仓库暂无统一 metrics 系统，首期建议：

1. 结构化日志：搜索耗时、错误、provider、降级状态、任务重试。
2. 管理接口：返回 active/ready provider、构建进度、队列堆积。
3. 告警前置指标（可先日志聚合）：`p95/p99`、错误率、队列积压、失败重试次数。

后续再接入统一 metrics（如 Prometheus）时复用同一指标语义。

### 13.15 分阶段交付（建议）

1. **Phase 1（L1 + Bleve）**  
   完成模型/Provider 抽象、Bleve 实现、`/api/spaces/:spaceId/search`、基础权限过滤、分页排序、最小测试集。
2. **Phase 2（任务系统 + 状态机）**  
   完成 `search_index_jobs`、后台 worker、全量重建、ready/active 切换、回滚与审计。
3. **Phase 3（外部 Provider）**  
   接入 Meili/Typesense、能力探测、降级策略、后台联动操作。
4. **Phase 4（L2 增强）**  
   高亮、typo、同义词、facets、复杂排序与性能优化。

> 结论：按上述路径，全文检索可在不破坏当前分层与权限体系的前提下逐步上线，且支持可控切换与回滚。

启用 ONLYOFFICE 时，导入器也接受扩展名为 .xlsx、含有 Office 文件加密流的复合文档，保留原始密文。打开密码由 ONLYOFFICE 在查看或编辑时询问。
