# bugodoc 前端统一开发文档（`apps/web`）

**Last Updated**: 2026-02-28  
**适用对象**: 前端工程师、全栈工程师、AI Agent  
**目标**: 用一份文档覆盖前端开发、联调、构建、SSR、发布与排障；并把每个关键配置项对应到“来源文件 + 消费代码 + 运行影响”。

---

Markdown 编辑器的「一键排版」会整理全文标题、段落和列表之间的空行，并把连续的中文编号（如 1、和 2、）转换成 Markdown 有序列表，长条目换行后与正文对齐。预览与阅读页按相同规则显示块间距，排版支持一次撤销。

## 1. 当前状态（结论先看）

截至 2026-02-28，前端主链路已可用：

1. 认证链路：登录、注册、会话恢复、回跳。
2. 编辑工作台：空间树 + Markdown 编辑 + 预览 + 自动保存 + 冲突处理。
3. 阅读页 SSR：Go 调 Node Worker，前端负责 Worker 渲染实现。
4. 管理后台：用户、空间、文档、主题、系统配置、审计、个人资料页面。
5. 空间治理增强：后台新建空间、分类管理、封面上传/系统生成、成员管理。
6. 目录树拖拽：同级重排 + 跨父级移动。

当前重点：

1. 阅读页 SSR 一致性自动化与性能加固。
2. 预览链路稳定性（sanitize、滚动同步、样式注入、DropdownMenu 约束）持续防回归。

---

## 2. 技术栈与工程边界

核心栈：

1. React 19 + TypeScript 5.9（`strict`）
2. Vite 7
3. React Router DOM 7
4. CodeMirror 6
5. React Markdown + remark/rehype（含 sanitize）
6. Radix UI + shadcn/ui
7. Tailwind CSS 4

必须遵守的工程边界：

1. 后端业务 API 调用禁止页面层直连 `fetch`；统一走 `apps/web/src/data-access/*`。
2. 成功/失败优先依据 `JsonResult.code`，不是仅看 HTTP 状态码。
3. `DropdownMenu` 默认必须 `modal=false`，且不允许绕过封装直接使用 Radix 原始包。
4. 以下预览根选择器是稳定契约，不可随意改名：
   - `#plaindoc-preview-pane`
   - `.plaindoc-preview-pane`
   - `#plaindoc-preview-body`
   - `.plaindoc-preview-body`

### 2.1 强制代码规范（前端）

1. TypeScript 保持 `strict: true`；禁止新增 `any` 绕过类型系统。确需兜底时使用 `unknown + type guard`，并写明原因。
2. API 协议字段改动必须同时更新：
   - `apps/web/src/data-access/types.ts`
   - `apps/web/src/data-access/http/adapter.ts`
   - 对应页面消费逻辑
3. 禁止新增 `window.alert/window.confirm/window.prompt`；统一使用项目内对话框封装（`ConfirmDialog` / prompt 封装）。历史遗留调用应逐步替换。
4. 复杂分支、时序逻辑和兼容性处理必须补充简洁中文注释，注释说明“目的/边界”，不解释语法。
5. 菜单、抽屉等局部交互状态优先下沉到子组件，避免放在 `App.tsx` 根组件造成大范围重渲染。
6. 允许直接 `fetch` 的场景仅限：
   - 非业务 API 的外部资源探测/下载（如图片探测）
   - `multipart/form-data` 上传等 `data-access` 不便承载的链路
   - 阅读页 SSR 异步脚本内部的同源 HTML 抓取
   以上例外必须有注释说明原因与边界。
7. 前端UI组件需要考虑复用性和可维护下。适当的对UI组件进行抽象。
8. CodeMirror 6 依赖 `instanceof` 判断扩展类型，必须保持核心包单实例解析：
   - 直接 import 的 `@codemirror/*` 包必须写入 `apps/web/package.json`。
   - 新增核心扩展包时同步检查 `apps/web/vite.codemirror-dedupe.ts`。
   - 调试编辑器扩展异常时先执行 `npm ls @codemirror/state @codemirror/view -w @bugodoc/web`，确认没有多版本或重复实例。

### 2.2 强制代码规范（预览与阅读 SSR）

1. Markdown 渲染插件顺序必须保持：`rehype-raw -> rehype-sanitize -> rehype-katex`。
   Markdown 正文段落内的单次回车会显示为换行。编辑器预览和阅读页 SSR 使用同一渲染规则，空行仍分隔段落。
2. 修改 `rehype-sanitize` 时必须同时验证三件事：锚点属性保留、XSS 拦截、数学公式渲染。
3. 改动 `pre/code` 渲染器时必须确认锚点属性仍能透传到预览 DOM。
4. 任何会影响预览高度的改动（主题切换、外部样式、图片加载）都必须触发滚动映射重建。
5. 不可删除滚动重算关键机制：图片 `load/error`、`ResizeObserver`、`MutationObserver`。
6. 预览样式改动时必须同步更新 `apps/web/src/editor/wechat-export.ts` 中的 `WECHAT_CRITICAL_SELECTORS_BY_TYPE`，且不得移除 `inlineWechatCriticalStyles` 兜底链路。
7. 阅读页异步脚本必须依赖 `data-reader-*` hook，禁止依赖视觉 class 作为交互契约。
8. 阅读页不得暴露编辑态专用锚点属性（如 `data-source-line`、`data-anchor-index`）。

---

## 3. 目录与事实来源（Source of Truth）

优先阅读文件：

1. `apps/web/src/App.tsx`（路由解析、认证流程、编辑器主流程）
2. `apps/web/src/main.tsx`（样式注入、StrictMode 策略）
3. `apps/web/src/data-access/types.ts`（前后端契约类型）
4. `apps/web/src/data-access/http/adapter.ts`（请求、鉴权、冲突、错误模型）
5. `apps/web/vite.config.ts`（客户端构建与开发代理）
6. `apps/web/vite.ssr.config.ts`（SSR Worker 构建配置）
7. `apps/web/vite.codemirror-dedupe.ts`（CodeMirror singleton 依赖收敛配置）
8. `apps/web/src/ssr/worker-entry.ts`（Worker 协议入口）
9. `apps/web/src/ssr/render-space-reader.tsx`（阅读页 SSR HTML 生成）
10. `apps/web/src/ssr/render-space-reader.async-script.ts`（阅读页异步增强脚本）
11. `apps/web/src/ssr/reader-mermaid-runtime.js`（阅读页 Mermaid 浏览器端渲染）
12. `apps/web/src/ssr/ReaderImageViewerShell.tsx`（阅读页图片浏览器壳层组件）
13. `apps/web/src/ssr/reader-image-viewer-runtime.js`（阅读页图片浏览器独立运行时）
14. `apps/web/scripts/check-dropdown-menu-modal.mjs`（DropdownMenu 规范门禁）

目录职责：

1. `src/data-access/`：API 契约、请求网关、会话与错误策略。
2. `src/editor/`：编辑器、预览渲染、sanitize、滚动同步。
3. `src/admin/`：后台入口、角色菜单、治理页面。
4. `src/ssr/`：阅读页 Worker 协议、SSR 渲染与异步增强。
5. `src/components/ui/`：UI 基础组件封装与行为约束。

---

## 4. 配置系统（来源、优先级、消费点）

### 4.1 前端环境变量来源与优先级

来源文件：`apps/web/.env.example`（注释已给出规则）。

约定：

1. 浏览器端仅暴露 `VITE_*` 变量。
2. `.env` 变更后需重启 Vite dev server。
3. 不要把密钥放在前端环境变量（会打包进客户端）。

### 4.2 前端配置矩阵（含消费位置）

| 配置项 | 默认值 | 来源文件 | 主要消费位置 | 作用与影响 |
| --- | --- | --- | --- | --- |
| `VITE_API_BASE_URL` | `/api` | `.env*` | `apps/web/src/data-access/index.ts` | 决定前端 API 基础前缀；若填绝对地址则不依赖 Vite 反代。 |
| `VITE_DEV_PROXY_TARGET` | `http://localhost:8080` | `.env*` | `apps/web/vite.config.ts` | 仅开发态生效，决定 `/api` `/r` `/uploads` 与 fallback 路由代理到哪个后端地址。 |
| `import.meta.env.DEV` | Vite 注入 | 构建时注入 | `apps/web/src/main.tsx` | 开发态关闭 StrictMode 双挂载，减少编辑器滚动容器抖动。 |
| `PACKAGE_VERSION` | `3.2.1`（define） | `vite.config.ts` / `vite.ssr.config.ts` | 构建常量 | 供 `mathjax-full` 浏览器构建读取，避免走 Node `require` 分支。 |

### 4.3 SSR Worker 运行时环境（前后端交界）

这些变量由后端进程注入给 Node Worker，前端代码只负责读取：

| 配置项 | 读取位置 | 说明 |
| --- | --- | --- |
| `SSR_PROTOCOL_VERSION` | `apps/web/src/ssr/worker-entry.ts` | Worker 握手和 render 请求协议版本，默认 `v1`。 |
| `SSR_WORKER_ENTRY` | 后端 `main.go` 校验与启动 | 必须指向已构建的 `worker-entry.js` 文件（不是目录）。 |
| `SSR_WORKER_EXEC` | 后端 `main.go` 校验与启动 | Node 可执行命令（如 `node`）；后端用 Node 启动 Worker 时会自动加 `--no-opt`，降低大空间导出 SSR 渲染触发 Node/V8 原生崩溃的概率。 |

注：`SSR_WORKER_ENTRY` 文件存在性、类型校验发生在后端启动阶段，见 `apps/server/cmd/server/main.go` 的 `validateSSRWorkerRuntime`。

---

## 5. 路由与请求归属（开发态 vs 生产态）

| 路径 | 开发态（`vite dev`） | 生产态 | 关键来源文件 |
| --- | --- | --- | --- |
| `/login` `/register` `/editor/*` `/admin/*` | Vite + React App | 后端 `web_spa.go` 回 `dist/index.html` | `apps/web/src/App.tsx`, `apps/server/internal/server/web_spa.go` |
| `/api/*` | Vite 代理到后端 | 后端 API | `apps/web/vite.config.ts`, `apps/server/internal/server/router.go` |
| `/r/*` | Vite 代理到后端阅读 SSR | 后端阅读页 SSR（Go -> Worker） | `apps/web/vite.config.ts`, `apps/server/internal/server/router.go` |
| `/uploads/*` | Vite 代理到后端 | 后端静态/图床回源 | `apps/web/vite.config.ts`, `apps/server/internal/server/router.go` |
| 其他非 Web 路由 | fallback 代理到后端 | 后端路由 | `apps/web/vite.config.ts` 的 fallback 正则 |

说明：

1. `vite.config.ts` 中 fallback 正则明确“仅 Web 路由由 Vite 处理，其余路径统一转发后端”。
2. 生产态中，后端通过 `WEB_DIST_DIR` 解析 SPA 产物并注册 `/login` `/register` `/editor/*` `/admin/*`。

---

## 6. 数据契约与网关（必须读）

### 6.1 契约真值来源

`apps/web/src/data-access/types.ts` 是前端契约真值来源，覆盖：

1. 基础实体：`User`、`Space`、`TreeNode`、`Document`、`DocumentRevision`。
2. 认证协议：`AuthLoginInput`、`AuthMfaChallenge`、`AuthSession`、`AuthLoginOptions`。
   - 站点和后台的密码登录与注册复用 Google Authenticator 验证界面。设置挑战提供二维码和手动密钥，验证挑战只要求输入六位动态码。认证适配器在验证通过后保存会话。
   - 后端启用 Passkey 且浏览器支持 WebAuthn 时，站点和后台登录页提供「使用 Passkey 登录」。该入口供具有本地密码的账号使用。设备验证通过后，认证适配器按统一会话协议保存登录状态，页面按原登录回跳逻辑继续。
3. 后台协议：`AdminIdentity`、`AdminUser`、`AdminSpace`、`AdminDocument`、`AdminTheme`、`AdminSystemConfig`、`AdminAudit*`。
4. 错误模型：`ConflictError`（文档/配置版本冲突）。

后台系统配置页约定：

1. `data-retention` 的前端草稿结构在 `AdminSystemConfigsPage.tsx` 中维护，保存字段必须与后端 `validateDataRetentionConfig` 保持一致。
2. 文档历史版本清理使用 `cleanupTables` 中的 `document_revisions` 开关，以及 `documentRevisionRetentionCount` 数值；默认每个文档保留最近 30 份历史记录，并回收因此无引用的 Office 历史文件实体。
3. 立即清理按钮调用 `DataGateway.admin.runDataRetentionCleanup()`，结果提示需展示 `deletedDocumentRevisions` 和 `deletedAttachmentBlobs`，避免管理员误判历史版本或其关联文件实体未清理。

后台壳页能力模型约定：

1. `AdminIdentity.capabilities.canViewSpaceManagement` 决定普通登录用户是否展示“空间管理”入口。
2. `AdminIdentity.capabilities.canManageSpace` 决定是否展示完整空间治理按钮组。
3. 分享中心对所有已登录用户开放，但普通登录用户只显示“我的分享”，且仅在自己创建的分享行显示改码、延期、设永久、取消等操作；管理员再额外展示“分享管理”与行内治理动作。
4. 前端菜单与右侧操作区必须同时消费这组能力，不允许只靠角色名做判断。

ONLYOFFICE 相关字段约束：

1. `Document.format`、`TreeNode.documentFormat`、`AdminDocument.format` 是前端判别 Markdown/Word/Excel 的真值字段。
2. Office 文档需消费 `sourceBlobId/sourceFileName/sourceMimeType/contentVersion`，不能假设正文一定来自 `contentMd`。
3. 管理后台文档页的格式徽标与格式筛选直接依赖 `AdminDocument.format`，不要在组件层用标题或后缀名猜测类型。

图床配置相关约束：

1. `apps/web/src/settings/image-hosting.ts` 负责把后台 `image-hosting` 配置归一化为前端真值结构。
2. 管理台必须分别编辑 `imageUploadPathTemplate` 与 `attachmentUploadPathTemplate`；不要再把附件路径写回旧的 `uploadPathTemplate` 语义。
3. 编辑器预览若启用 Mermaid 延迟渲染，滚动同步与 TOC 必须跟随“当前已渲染的预览内容”，不能只订阅编辑区实时文本。

### 6.2 HTTP Adapter 行为模型

实现文件：`apps/web/src/data-access/http/adapter.ts`。

关键规则：

1. `request()` 统一组装 headers、鉴权、`credentials`、`JsonResult` 解析。
2. 会话检查优先读取登录 Cookie。访问令牌失效时，页面启动和普通鉴权请求都会尝试续签，使用 HttpOnly 刷新 Cookie，缺少 Cookie 时兼容本地保存的刷新令牌。续签后普通请求自动重试一次。
3. 同页并发续签共用一个请求。支持 Web Locks 的浏览器在同源标签页间协调轮换。明确收到会话失效后，才派发 `AUTH_UNAUTHORIZED_EVENT` 并清理相应本地令牌。网络或服务暂时异常保留会话，启动检查失败可在当前页面重试。
4. 若 `code=4002/4010` 或 HTTP `409` 且有 `latestDocument`，抛 `ConflictError`。
5. `response.ok` 但 `JsonResult.code != 0` 同样视为业务失败。

文档查看密码由编辑器工具栏的「文档锁设置」管理，界面根据 `GET /api/docs/:docId/lock` 返回的 `canManage` 显示入口。编辑器收到 `DocumentLockedError` 时显示解锁面板，验证成功后重新读取文档。同源解锁凭据由浏览器以 HttpOnly Cookie 携带。

### 6.3 认证失效事件链路

1. 事件定义：`apps/web/src/data-access/auth-events.ts`（`plaindoc.auth.unauthorized`）。
2. 事件触发：`adapter.ts` 在受保护请求的续签确认失败后派发。
3. 事件消费：`apps/web/src/App.tsx` 监听后执行登录态清理与跳转。

### 6.4 管理后台高风险写操作令牌

前端逻辑在 `adapter.ts`：

1. 先调用 `POST /admin/operation-tokens` 申请一次性 token。
2. 再在目标写请求头里注入 `X-Admin-Operation-Token`。
3. 后端中间件对 token 做操作者、操作类型、目标绑定校验。

### 6.5 认证风控（验证码 + 封禁）前端契约

契约文件与字段来源：

1. 类型定义：`apps/web/src/data-access/types.ts`
   - `AuthLoginInput`：新增 `captchaId`、`captchaAnswer`
   - `AuthRegisterInput`：注册入参新增 `captchaId`、`captchaAnswer`
   - `AuthCaptchaChallenge`：`captchaId`、`captchaImageDataUrl`、`level`、`expiresInSeconds`
   - `level` 语义为验证码位数（例如 `4/5/6`），用于提示“输入几位数字”
2. 网关实现：`apps/web/src/data-access/http/adapter.ts`
   - `HttpRequestError` 新增 `data` 字段，透传后端 `JsonResult.data`
3. 业务编排：`apps/web/src/App.tsx`
   - 解析风控错误码与 `data`
   - 维护 `authChallenge` 状态并分发给登录/注册与后台登录组件

错误码约定（前端必须识别）：

1. `1008`：`CAPTCHA_REQUIRED`
2. `1009`：`CAPTCHA_INVALID`
3. `1010`：`AUTH_TEMPORARILY_LOCKED`

页面组件消费点：

1. `apps/web/src/components/AuthPanel.tsx`
   - 登录/注册共用验证码展示与提交
   - 站点登录、注册和对应的二次验证共用 `SiteAuthLayout` 的居中单栏表单，沿用原登录页配色。顶部 BUGO 标志链接到首页，登录密码可以切换显示状态。
2. `apps/web/src/components/AdminAuthPanel.tsx`
   - 后台登录同样支持验证码会话
3. `apps/web/src/admin/AdminApp.tsx`
   - 透传 `authChallenge` 到后台登录面板

状态流约束：

1. 收到 `1008/1009` 时：
   - 展示后端返回的 `captchaImageDataUrl`
   - 下一次提交必须附带 `captchaId + captchaAnswer`
2. 收到 `1010` 时：
   - 清空验证码会话
   - 展示封禁提示（优先使用 `retryAfterSeconds`/`lockedUntil`）
3. 登录成功、登出或会话切换时必须清空 `authChallenge`，防止复用旧会话。

---

## 7. 编辑器预览链路与硬约束

### 7.1 sanitize 与 Markdown 渲染

关键文件：

1. `apps/web/src/editor/markdown-sanitize.ts`
2. `apps/web/src/editor/markdown-shared.ts`
3. `apps/web/src/editor/constants.ts`

约束要点：

1. `rehype-raw` 开启后必须配合 sanitize 白名单。
2. `data*` 属性必须保留，否则滚动映射/锚点功能会失效。
3. `code` 节点需保留 `math-inline` / `math-display`，否则公式渲染回归。
4. 链接/资源协议白名单只放行安全协议（阻断 `javascript:` 等）。
5. 编辑页预览与阅读页对外部 HTTP(S) 链接统一补 `target="_blank"` 与 `rel="noopener noreferrer nofollow"`；同源链接与页内锚点保持原行为。

### 7.4 文档历史版本弹窗

关键文件：

1. `apps/web/src/components/DocumentRevisionHistoryDialog.tsx`
2. `apps/web/src/components/DocumentRevisionHistoryDialog.test.tsx`
3. `apps/web/src/data-access/types.ts`
4. `apps/web/src/data-access/http/adapter.ts`
5. `apps/web/src/App.tsx`

约束要点：

1. 历史版本列表、详情和恢复必须走 `dataGateway.document`，组件内不得直接 `fetch`。
2. 列表接口只消费摘要；选中某个版本后再调用详情接口，避免一次性拉取大量正文。
3. Markdown revision 使用 `@codemirror/merge` 做只读 diff；Office revision 只展示文件元数据和恢复入口，不做文本 diff 或二进制 diff。
4. 当前编辑器存在未保存内容时必须禁用恢复，避免把本地草稿静默覆盖；Office 文档不能用 Markdown 正文差异判断，必须把 ONLYOFFICE dirty 状态映射后的 `saveStatus=ready` 视为未保存。
5. 恢复前必须二次确认，确认文案包含版本号、创建时间和创建人；恢复请求必须携带当前 `baseVersion`。
6. 恢复成功后必须同步编辑器当前内容、版本号、保存状态和最后保存内容，避免恢复完成后仍被误判为未保存。
7. Office 文档恢复成功后必须重载 ONLYOFFICE 编辑配置；只更新 source 文件元数据不足以让当前编辑器实例切换到恢复后的 blob。

### 7.2 滚动同步依赖项

关键实现：`apps/web/src/editor/use-scroll-sync.ts`。

稳定契约：

1. 锚点选择器来自 `BLOCK_ANCHOR_SELECTOR`。
2. 预览正文容器选择器来自 `PREVIEW_BODY_SELECTOR`。
3. 预览主题/自定义样式变更后要重建映射，否则出现漂移。

### 7.3 预览样式注入

`apps/web/src/main.tsx` 使用 `?inline` + `<style>` 注入：

1. KaTeX 样式
2. 应用样式
3. Google Sans Code 字体样式

目的：避免依赖外部 `<link>`，降低构建路径与 SSR 样式不一致风险。

---

## 8. 阅读页 SSR（前端侧）深度说明

空间入口 `/r/:spaceId` 默认打开首篇可读文档的阅读 SSR。左侧显示当前空间的文档目录，有文档写权限的用户可从右侧内容区进入编辑。Markdown 工作区与内嵌编辑器共用编辑工具栏，工具栏位于右侧内容区、正文上方；窄屏时，目录排列在编辑内容区之前。目录操作和文档保存由工作区 API 复核权限。

### 8.1 SSR Worker 构建配置逐项含义

配置文件：`apps/web/vite.ssr.config.ts`。

| 配置项 | 当前值 | 含义 | 影响 |
| --- | --- | --- | --- |
| `build.ssr` | `src/ssr/worker-entry.ts` | Worker 入口 | 生成可被后端启动的 SSR Worker 程序。 |
| `build.outDir` | `dist-ssr` | 输出目录 | 后端通常读取 `apps/web/dist-ssr/worker-entry.js`。 |
| `build.assetsDir` | `web-assets` | 资源目录前缀 | 与客户端构建对齐，避免 `/assets` 路由冲突。 |
| `build.ssrEmitAssets` | `true` | SSR 构建也落盘静态资源 | 保证字体/KaTeX 等资源可用。 |
| `build.emptyOutDir` | `true` | 构建前清理目录 | 避免历史 hash 文件污染发布。 |
| `build.target` | `node20` | Worker 运行时目标 | 与部署 Node 版本保持一致。 |
| `build.minify` | `false` | 禁止压缩 | 便于排障与堆栈定位。 |
| `build.sourcemap` | `true` | 生成 sourcemap | 便于线上错误追踪。 |
| `ssr.noExternal` | `true` | 强制内联依赖 | 降低外部依赖分发复杂度。 |
| `rollupOptions.output.entryFileNames` | `worker-entry.js` | 固定入口文件名 | 简化后端 `SSR_WORKER_ENTRY` 配置。 |

### 8.2 构建产物与存在性检查

默认产物：

1. Worker 入口：`apps/web/dist-ssr/worker-entry.js`
2. Worker 资源：`apps/web/dist-ssr/web-assets/*`

根目录 `Makefile` 已提供前置检查：

1. `make server-dev-ssr` 会先检查 `dist-ssr/worker-entry.js` 是否存在。
2. 后端启动时再次校验 `SSR_WORKER_ENTRY` 必须存在且是文件。

### 8.3 Worker 协议与渲染流程

关键文件：

1. `apps/web/src/ssr/protocol.ts`（握手 + render 消息结构）
2. `apps/web/src/ssr/worker-entry.ts`（stdin JSONL -> render -> stdout JSONL）
3. `apps/web/src/ssr/render-space-reader.tsx`（渲染完整 HTML）

流程：

1. 后端发送 `handshake`，校验 `version`。
2. 后端发送 `render`（含 `id`、`route`、`payload`）。
3. Worker 返回 `{ ok: true, html, head, metrics }` 或错误对象。

### 8.3.1 ONLYOFFICE 阅读模式

1. `render-space-reader.tsx` 会按 `document.format` 分成 Markdown SSR 与 Office 容器模式。
2. 使用 ONLYOFFICE 时，阅读页与分享页输出只读容器，由 `render-space-reader.async-script.ts` 挂载。未配置 ONLYOFFICE 时，已有 Word 和 Excel 文档走本地 HTML 阅读。
3. Office 模式必须隐藏 Markdown 导出、PDF 打印、TOC 和滚动同步相关 UI。
4. 只读配置由后端 `onlyoffice/view-config` 接口生成，前端不得自行拼接 token 或 Document Server URL。
5. 页面上的文档查看密码校验先于 ONLYOFFICE 加载。通过设备或浏览器发起的阅读和分享访问，需在解锁表单中完成校验后才能加载正文及文档预览。

### 8.3.2 Mermaid 阅读页增强

1. Markdown 阅读页 SSR 对 `mermaid` fenced code block 只输出占位容器，不直接在 Worker 内执行 Mermaid 渲染。
2. `render-space-reader.async-script.ts` 会动态加载 `reader-mermaid-runtime.js`，在浏览器端把 `Mermaid 图渲染中...` 替换成真实 SVG。
3. Mermaid 容器必须保留 `data-reader-hook='mermaid'`、`data-reader-mermaid-status`、`data-reader-mermaid-source='1'`，否则异步增强会失效并一直停留在 loading。

### 8.3.3 图片浏览器阅读页增强

1. 阅读页图片浏览器采用“SSR 壳层组件 + 独立浏览器运行时”模式实现，壳层位于 `ReaderImageViewerShell.tsx`，运行时位于 `reader-image-viewer-runtime.js`。
2. `render-space-reader.async-script.ts` 只负责在页面初始化、文档内部切换完成、Mermaid 渲染完成后加载并调用图片浏览器运行时，避免把状态机和 DOM 操作耦合进主异步脚本。
3. 图片浏览器运行时只扫描 `#plaindoc-preview-body` 下的 `img`、正文 inline `svg` 和 Mermaid 渲染后的 SVG，并通过 `data-reader-image-viewer-target='1'` 标记可点击媒体。
4. 如果后续要替换这套图片浏览器，优先替换 `ReaderImageViewerShell.tsx` 与 `reader-image-viewer-runtime.js`，不要把行为散落回 `render-space-reader.tsx` 或 Markdown 渲染组件。

### 8.3.4 大正文阅读

正文达到 128 KiB 的标准 Markdown/GFM 或导入纯文本可使用轻量外壳。Worker 在 `#plaindoc-preview-body` 保留正文占位，Go 在发送响应前填入完整正文。大纲最多展示前 120 个标题，正文图片按需加载，屏幕上的长正文块按视口绘制。打印仍包含完整正文。

大正文不把 Markdown 原文放进 `#plaindoc-reader-state`。点击导出时，阅读脚本通过现有导出权限接口获取同版本原文，再沿用本地资源链接改写与下载流程。公式、Mermaid 和自定义 Markdown 标记沿用原有渲染插件链，大正文的代码块省略语法着色并保留复制功能。

### 8.4 阅读页 DOM Hook 契约（不能随意改）

`render-space-reader.tsx` 与 `render-space-reader.async-script.ts` 共同依赖：

1. `data-reader-doc-link`
2. `data-reader-doc-id`
3. `data-reader-hook='tree-*'`
4. `data-reader-hook='article-shell'`
5. `data-reader-hook='progress'`
6. `data-reader-hook='main'`
7. `data-reader-hook='sidebar'`
8. `data-reader-active`
9. `data-reader-label-active`
10. `data-reader-hook='outline'` / `outline-link`
11. `data-reader-hook='mermaid'`
12. `data-reader-mermaid-status`
13. `data-reader-mermaid-source='1'`
14. `data-reader-hook='image-viewer'`
15. `data-reader-hook='image-viewer-backdrop'`
16. `data-reader-hook='image-viewer-stage'`
17. `data-reader-hook='image-viewer-content'`
18. `data-reader-hook='image-viewer-close'`
19. `data-reader-hook='image-viewer-prev'`
20. `data-reader-hook='image-viewer-next'`
21. `data-reader-hook='image-viewer-zoom-out'`
22. `data-reader-hook='image-viewer-zoom-in'`
23. `data-reader-hook='image-viewer-original'`
24. `data-reader-hook='image-viewer-rotate'`
25. `data-reader-hook='image-viewer-index'`
26. `data-reader-hook='image-viewer-scale'`
27. `data-reader-image-viewer-target='1'`

规则：异步增强脚本应依赖 `data-reader-*`，而不是视觉 class。

---

## 9. 管理后台前端规则

关键文件：

1. `apps/web/src/admin/AdminApp.tsx`
2. `apps/web/src/admin/routes.ts`
3. `apps/web/src/components/ui/dropdown-menu.tsx`
4. `apps/web/scripts/check-dropdown-menu-modal.mjs`

规则：

1. 菜单由“角色 + 能力视图”动态生成：`platform_admin` 与 `space_admin` 保持完整后台，普通登录用户至少能看到个人信息和分享中心的“我的分享”，空间成员再额外看到空间管理。
2. `DropdownMenu` 默认 `modal=false`，禁止写 `modal=true`。
3. 门禁脚本会扫描源码：
   - 阻止绕过封装直接 `import @radix-ui/react-dropdown-menu`
   - 阻止 `<DropdownMenu modal={true}>` 与等价写法
4. 左下角用户徽章也必须跟随 `roles` 动态展示：`platform_admin` 显示平台管理员，`space_admin` 显示空间管理员，普通登录用户显示普通用户。
5. `AdminProfilePage` 对所有已登录用户可编辑，保存昵称、头像、密码都必须走 `dataGateway.admin`；不要再按管理员角色禁用表单按钮，角色只影响左侧菜单、空间管理页和分享中心行内动作能力。
6. 后台概览读取各管理列表返回的 `pagination.total`。用户、空间和文档采用列表默认口径，计入正常和封禁记录。平台管理员可查看用户数和保留的审计记录总数，空间管理员可查看其授权范围内的空间和文档数。加载失败时提供重试。
7. 平台管理员在「用户管理 → 登录 IP」为指定账号填写允许的 IPv4 和 IPv6 地址。每行一个地址，清空并保存即可解除限制。
8. 平台管理员可在「用户管理」的账号操作中选择「重置二次验证」并确认。目标账号的现有会话和已绑定的 Passkey 都会失效，下次密码登录需要重新绑定 Google Authenticator。
9. 登录用户可从首页头像菜单的「个人设置」进入个人信息页，查看、添加和移除自己的 Passkey。添加凭据需在登录后十分钟内完成，设备验证使用浏览器原生 WebAuthn 提示。
10. 所有登录用户可在「个人设置 → API 密钥」创建和撤销自己的密钥，并查看最近使用时间。创建时可分别选择「创建文档」「编辑正文」「读取和搜索」「管理文档和目录」「上传和管理文件」「下载和导出」权限。界面通过 `dataGateway.admin` 管理凭据，完整密钥仅在创建成功后显示一次。 [文档 API v1](./BACKEND_DEVELOPER_GUIDE.md#文档-api-v1)

### 备份管理

- 平台管理员在「系统治理 → 备份管理」打开 `/admin/backup`。菜单和路由通过管理员角色及 `/api/admin/me` 返回的 `canManageBackups` 能力判断。
- 选择 OSS、COS 或城通网盘，填写对应目标位置和凭据。OSS 和 COS 需要存储地域、存储桶和访问密钥，支持可选前缀。城通网盘填写开放接口 Session Token 和可选文件夹 ID。相同渠道编辑时，凭据留空会保留已保存的值。
- 选择每日执行时间与时区并启用定时备份。配置完成后也可以使用「立即备份」手动运行。页面显示下一次计划和最近一次结果，运行中按间隔刷新状态。
- `AdminBackupPage` 使用 `dataGateway.admin` 调用备份接口，HTTP Adapter 为保存和手动执行分别签发一次性操作令牌。前端测试覆盖渠道切换、密钥输入、状态更新与权限入口。

### 首页与我的空间

- 首页、分类和搜索导航的「API 文档」打开 `/api-docs`。公开页面使用 Go 模板渲染，支持按路径、方法或关键词筛选接口、展开参数和复制 curl 示例。窄屏通过分类导航进入。

- 主站导航使用 BUGO 字标，浏览器标签页使用同一字标的闪电 B 图标。

- 首页、分类页和搜索页只在配置备案号时显示页脚，内容为备案链接。
- 首页顶部和文档阅读页目录上方提供全文搜索，手机可点阅读页顶部的放大镜。提交关键词后在当前标签页打开 `/search`，跨空间匹配用户可阅读的标题和正文。结果显示所在空间及命中摘要，支持翻页。关闭站点全文检索时隐藏搜索入口，分享页保持独立导航。
- 首页空间卡片和「我的空间」条目在当前标签页打开首篇可读文档。阅读页左侧只显示当前空间的文档目录，切换空间通过「返回首页」。手机端在顶栏提供返回首页和目录入口。未设置封面的空间显示自动排版的标题图片。
- 桌面阅读页可拖动目录栏右边缘调节宽度，也可聚焦分隔条后按左右方向键。宽度保存在当前浏览器，刷新或在目录中切换文档时继续使用。窄窗口按可用宽度限制侧栏，移动端仍从顶栏打开目录抽屉。
- 平台管理员可从首页或分类页打开所有正常空间。后台「空间管理 → 设置 → 查看目录」进入阅读页左侧目录，可展开文件夹并打开文档。后台「文档管理 → 详情 → 查看正文」打开当前文档。
- 登录用户点击首页「新建空间」时在当前页面打开弹窗，完成后进入示例文档。工作区列表（`/editor`）也提供新建空间弹窗。本人拥有的空间在封面右上角显示三点按钮，可在当前页打开「管理空间」弹窗。首页头像菜单仅为平台管理员及空间管理员展示「后台管理」。
- 空间所有者可新建文档、改名、按注册邮箱邀请成员，以及在「成员与权限」中选择文档后逐人配置可读、可编辑以及是否允许复制，或继承空间角色、禁止访问。「可导出」独立配置，关闭后阅读与分享页隐藏产品内的 Markdown、PDF 和 Office 原文件导出入口。首页、分类页与「我的空间」复用 `WorkspaceHome` 中的管理表单。弹窗按基本信息、文档、成员与权限分区，内嵌编辑器的返回按钮回到管理表单。首页创建空间后打开示例文档的阅读预览；常规工作台从编辑器返回「我的空间」列表。阅读页向有写权限的用户提供「编辑文档」，编辑器可返回该文档的阅读页。工作区页面统一使用 `dataGateway.workspace`。
- 「管理空间」的文档区按空间目录树展示。每个文件夹及带子文档的旧导入节点默认收起，展开后才渲染其中的条目。文档在所属目录内打开。成员权限选择器使用完整路径区分同名文档，并按单篇文档 ID 保存设置。
- `/editor/:spaceId` 与 `/editor/:spaceId/:docId` 继续承载编辑器。目录顶部「新建文档」直接创建空白 Markdown 并聚焦正文。编辑器切换文档前检查正文是否还有未保存的修改。模板、Word、表格和导入通过目录快捷菜单打开。单篇文档编辑权限也可进入编辑器，目录结构操作由空间权限控制。

- 管理后台「文档管理」的「详情」显示打开、查看、编辑和下载次数，按现有文档管理范围授权。查看是打开的子集，按阅读与分享页成功访问记录。统计范围随审计日志保留周期。
- 平台管理员可在「审计日志」中选择「文档使用」模块，按用户 ID、文档 ID、时间范围查看正文读取、查看、编辑保存、复制和下载明细。

- 阅读页左侧的加号打开「添加到目录」弹窗。这里可以新建 Markdown 文档、新建空文件夹、上传任意格式的单个文件或上传文件夹，并选择空间根目录或已有文件夹。创建文档后右侧进入编辑，可预览的单个文件上传后打开阅读预览。上传无法预览的文件、上传文件夹或导入 ZIP 时原地更新目录，并继续显示当前文档。表单位于 `apps/web/src/workspace/ReaderCreateDocumentForm.tsx`，弹窗和目录刷新由 `apps/web/src/ssr/render-space-reader.async-script.ts` 处理。
- 编辑器的目录快捷菜单提供任意格式文件导入及「上传文件夹」。上传文件夹会保留根文件夹名称和相对路径。浏览器拖放能提供空目录信息，原生目录选择器返回文件及其路径。编辑器导入后保留当前文档。
- 普通目录、保存位置和搜索结果隐藏已存在的点号文件与文件夹，隐藏文件夹的内容随目录一起隐藏。上传选择器跳过点号项，新建和重命名时会校验名称。
- 阅读页和编辑器直接导入 ZIP 后会展开同名目录并显示解压内容，目录名去掉 `.zip` 后缀。文件夹里的 ZIP 在它原来的位置展开。
- 阅读页和编辑器目录按文件类型显示图标。导入的 Markdown 和受支持的 Office 文件使用各自的阅读与编辑流程。带有 `importedFileKind: "text"` 的文档以纯文本显示和编辑。带有 `"unsupported"` 的文件在目录中显示名称，点击时在当前页提示「文件无法打开」。目录条目带有 `importedOriginalDownloadUrl` 时，弹窗提供「下载原文件」。编辑器通过 `WorkspaceGateway.downloadImportedOriginal` 读取下载响应和原文件名。
- 空间管理可在「权限范围」选择无法预览的文件，并按成员配置「可下载」。权限更新沿用文档成员权限契约的 `exportDenied` 字段。
- 导入的图片在目录里显示图片图标，点击后在当前页预览。工作区通过 `dataGateway.document.getDocument` 读取 `importedImageUrl`，适配层按 API 地址解析图片 URL。阅读页复用图片查看器支持放大。
- Markdown 阅读页的「编辑文档」在右侧内容区嵌入现有编辑器及工具栏，左侧目录与页面地址保留。内嵌编辑器和独立工作台都在暂停输入 800 毫秒后自动保存，自动保存期间保持编辑状态。点击「保存」会等待正在进行的保存并提交剩余修改，成功后在当前页面更新正文和大纲。通过左侧「阅读模式」退出时，有未保存内容会先确认，已保存的修改会反映在预览中。工具栏的「预览模式」可切换实时双栏，编辑器在左侧，Markdown 渲染在右侧。小于或等于 600px 时改为上下排列。

### 9.1 空间导入导出前端约束

关键文件：

1. `apps/web/src/admin/pages/AdminSpacesPage.tsx`
2. `apps/web/src/admin/components/AdminSpaceExportDialog.tsx`
3. `apps/web/src/admin/components/AdminSpaceImportDialog.tsx`
4. `apps/web/src/admin/space-transfer/AdminSpaceTransferTaskProvider.tsx`
5. `apps/web/src/admin/components/AdminSpaceTransferFloatingPanel.tsx`
6. `apps/web/src/data-access/types.ts`
7. `apps/web/src/data-access/http/adapter.ts`

规则：

1. 空间导入导出只能通过 `dataGateway.admin` 方法访问接口，页面层不得直接 `fetch`。
2. 后台登录态壳层必须挂载 `AdminSpaceTransferTaskProvider`；Provider 初始化时调用 `listSpaceTransferTasks({ status: "active" })`，再通过 `issueSpaceTransferStreamToken` 恢复 SSE。切换后台页面不能卸载 Provider，退出登录或卸载时必须关闭全部 subscription。
3. 导入/导出任务创建后必须通知 Provider，右下角 `AdminSpaceTransferFloatingPanel` 统一展示进行中任务、终态任务和清除动作；导出弹窗只收集参数并发起任务，导入弹窗只负责 inspect、预览和提交任务，长生命周期进度统一由 Provider 接管。
4. 全局浮层的导出下载必须点击时调用 `issueSpaceTransferDownloadToken` 重新签发一次性 `downloadUrl`，不能复用历史 completed 事件中的旧 token；弹窗内遗留完成态也不能自动消耗一次性 token。
5. 导入包没有封面时，Provider 在导入 completed 事件后统一生成默认封面、上传封面资产并更新空间元数据；刷新恢复的 completed 事件若缺失 inspect 运行时 meta，应先查询新空间是否无封面再补齐，并派发完成事件刷新空间列表；失败只提示“导入完成但封面生成失败”，不得阻断导入完成刷新。
5. SSE 事件和 token 接口返回的 `streamUrl` / `downloadUrl` 必须通过 `data-access/http/adapter.ts` 按 `VITE_API_BASE_URL` 归一化，避免前后端不同 origin 时请求打到前端域名。
6. EPUB 导出完成态必须使用 `.epub` 文件名，下载名由后端按空间名生成并清理路径非法字符；可回灌空间包使用 `.plaindoc`，Markdown 内容归档包使用 `.zip`。完成事件展示和手动下载文件名必须绑定任务启动时的格式，不能被完成后再次切换的选择框状态改写。
7. 导出弹层右侧说明区跟随格式切换，说明用途、包含内容、适合场景和注意事项。bugodoc 包是空间交换包，继续使用 `.plaindoc` 扩展名。Markdown ZIP 用于内容归档，EPUB 用于阅读。
8. bugodoc 包必须锁定“包含附件”和“包含 Office 源文件”为 true。EPUB 只锁定“包含 Office 源文件”，普通附件选项不得强制勾选，因为 EPUB 阅读包不会把普通附件作为空间交换内容导出。Markdown ZIP 允许按需关闭这些选项。
9. 导入文件选择器只接受 `.plaindoc` 和 `.epub`；普通 `.zip` 不能作为空间导入包。
10. EPUB 导入预览必须展示作者、出版日期、章节数、目录层级、图片数和 warnings；`.plaindoc` 预览不得回退展示 EPUB 专属统计。
11. EPUB 与 `.plaindoc` 导入都只负责创建新空间，弹窗只提交 inspect/commit，后续进度统一交给全局任务 Provider。
12. 导入完成态必须展示新空间的编辑器与阅读页入口，并刷新空间列表；如果 inspect 返回 `hasCover=false`，前端必须复用创建空间的浏览器默认封面生成逻辑上传并绑定封面。普通导入用户只允许执行纯封面绑定，不能借此更新名称、分类、可见性等其它空间元数据。
13. 导入或导出任务处于 running/progress 时禁止关闭弹层，避免丢失 completed 事件、下载入口或默认封面补齐；SSE 异常时必须转为 failed 状态并解锁弹层。
14. 导入或导出弹层关闭、组件卸载、任务完成或失败时必须关闭 SSE subscription，避免事件泄露；Provider 的 subscription map 同样必须在任务终态、清除、卸载时关闭。

---

## 10. 开发、构建、发布（推荐命令）

优先使用根目录 `Makefile`：

1. `make install`：安装依赖。
2. `make web-dev`：启动前端开发服务。
3. `make server-dev`：启动后端（默认关闭 SSR Worker）。
4. `make web-build`：构建 `dist + dist-ssr`。
5. `make web-build-ssr`：仅构建 `dist-ssr`。
6. `make server-dev-ssr`：检查 Worker 产物后启动后端 SSR。

等价 npm 命令：

1. `npm run web:dev`
2. `npm run web:build`
3. `npm run web:build-ssr`

前端最小门禁：

1. `npm run check:dropdown-menu -w @bugodoc/web`
2. `npm run web:build`

高风险改动附加验收（按需执行）：

1. 涉及后台权限/治理：`cd apps/server && go test ./internal/server -run TestRouter_Admin -count=1`
2. 涉及迁移与数据层：`cd apps/server && go test ./internal/storage/... -count=1`
3. 涉及滚动同步/sanitize/主题样式：
   - 手工验证长文档双向滚动（含长图）
   - 主题切换后再次滚动无漂移
   - 含内嵌 HTML 的 Markdown 正常渲染且恶意协议被拦截
   - 外链在编辑预览与阅读页均新窗口打开，且带 `nofollow`

---

## 11. 高频问题与排障路径

1. `make server-dev-ssr` 报 `SSR_WORKER_ENTRY` 相关错误：
   - 先执行 `make web-build-ssr`
   - 确认 `apps/web/dist-ssr/worker-entry.js` 存在且是文件
   - 若大空间导出时 SSR Worker 日志出现 Node/V8 `Fatal error`，确认后端启动日志里 Worker args 包含 `--no-opt`
2. 开发态 `/r` 或 `/uploads` 404：
   - 检查 `VITE_DEV_PROXY_TARGET`
   - 检查 `vite.config.ts` 代理配置是否被改动
3. 登录态频繁丢失：
   - 检查 `adapter.ts` 的 `403 + code=1001` 刷新与事件处理链路
4. 文档保存冲突处理失效：
   - 检查 `ConflictError` 分支（`4002/4010` 与 HTTP 409）
5. 阅读页目录激活/折叠异常：
   - 检查 `data-reader-*` hooks 是否被修改
6. 预览滚动同步漂移：
   - 检查 sanitize 是否误删 `data*`
   - 检查主题/样式变更后是否触发映射重建
7. 菜单弹出后页面“像被锁住”：
   - 检查是否出现 `DropdownMenu modal=true`

---

## 12. 快速定位（按任务）

1. 路由解析与认证回跳：`apps/web/src/App.tsx`
2. 会话鉴权与重试：`apps/web/src/data-access/http/adapter.ts`
3. 契约类型定义：`apps/web/src/data-access/types.ts`
4. 预览 sanitize 与 HTML 白名单：`apps/web/src/editor/markdown-sanitize.ts`
5. 滚动同步：`apps/web/src/editor/use-scroll-sync.ts`
6. 后台角色菜单与路由：`apps/web/src/admin/AdminApp.tsx`
7. SSR Worker 协议入口：`apps/web/src/ssr/worker-entry.ts`
8. 阅读页 SSR HTML：`apps/web/src/ssr/render-space-reader.tsx`
9. 阅读页异步增强：`apps/web/src/ssr/render-space-reader.async-script.ts`
10. DropdownMenu 规范门禁：`apps/web/scripts/check-dropdown-menu-modal.mjs`

---

## 13. 文档维护约定

1. 本文件是前端唯一口径文档。
2. 涉及配置、契约、SSR、路由、门禁规则变更时，必须同步更新本文件。
3. 新增说明必须附“来源文件 + 消费位置”，避免再次出现口径漂移。

空间阅读页在可写文件行末提供删除按钮，包括无法预览的导入文件。确认后通过工作区网关调用 `DELETE /api/nodes/:nodeId?leafOnly=true`，服务端校验权限并拒绝删除目录和含有子节点的文件。

文件夹行的删除按钮会提示递归删除范围，确认后走工作区节点删除接口。目录内有受限文档时禁止整目录删除；正在阅读的文档随目录删除时返回空间入口。

空间顶部的添加按钮默认保存到根目录。可写文档和文件夹行的添加按钮复用同一表单，并通过 `parentId` 预选保存位置。无法预览的导入项不可作为父节点。
