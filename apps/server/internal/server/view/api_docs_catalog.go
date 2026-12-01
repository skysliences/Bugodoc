package view

// APIDocsGroup organizes related operations in the public API reference.
type APIDocsGroup struct {
	ID          string
	Title       string
	Description string
	Endpoints   []APIDocsEndpoint
}

// APIDocsEndpoint describes a route and its public request and response contract.
type APIDocsEndpoint struct {
	ID          string
	Method      string
	Path        string
	Title       string
	Description string
	Scope       string
	Status      string
	Response    string
	Example     string
	Params      []APIDocsParameter
}

// APIDocsParameter describes how to send one endpoint parameter.
type APIDocsParameter struct {
	Name        string
	Location    string
	Type        string
	Description string
	Required    bool
}

const (
	apiDocsOK           = "200 OK"
	apiDocsCreated      = "201 Created"
	apiDocsFileResponse = "200 OK / 206 Partial Content"
	apiDocsTextResult   = "data 包含 docId、version 和 updatedAt。"
	apiDocsSourceResult = "data 包含 docId、version、contentVersion、fileName 和 updatedAt。"
	apiDocsDownload     = "本地存储返回文件字节和 Content-Disposition。对象存储可能返回 data.downloadUrl，另发请求下载时省略 Bugodoc 的认证头和文档密码。"
)

func documentAPIDocsGroups() []APIDocsGroup {
	spaceID := APIDocsParameter{Name: "spaceId", Location: "路径", Type: "string", Required: true, Description: "空间 ID，从空间列表的 items[].id 获取。"}
	nodeID := APIDocsParameter{Name: "nodeId", Location: "路径", Type: "string", Required: true, Description: "文件夹或文档的节点 ID，从目录的 items[].id 获取。"}
	docID := APIDocsParameter{Name: "docId", Location: "路径", Type: "string", Required: true, Description: "文档 ID，从目录的 documentId 或创建响应的 docId 获取。"}
	revisionID := APIDocsParameter{Name: "revisionId", Location: "路径", Type: "string", Required: true, Description: "历史修订 ID，从修订列表获取。"}
	attachmentID := APIDocsParameter{Name: "attachmentId", Location: "路径", Type: "string", Required: true, Description: "附件 ID，从附件列表获取。"}
	password := APIDocsParameter{Name: "X-Document-Password", Location: "请求头", Type: "string", Description: "文档加锁时必填。"}
	baseVersion := APIDocsParameter{Name: "baseVersion", Location: "JSON", Type: "integer", Required: true, Description: "当前 version，须为正整数。版本冲突时返回 409 和 data.currentVersion。"}
	baseContentVersion := APIDocsParameter{Name: "baseContentVersion", Location: "JSON", Type: "integer", Required: true, Description: "当前 contentVersion，须为正整数。版本冲突时返回 409 和 data.currentContentVersion。"}
	multipartVersion := baseContentVersion
	multipartVersion.Location = "表单"
	title := APIDocsParameter{Name: "title", Location: "JSON", Type: "string", Required: true, Description: "名称，去除首尾空白后为 1 至 255 个字符，避免以点号开头。"}
	parent := APIDocsParameter{Name: "parentId", Location: "JSON", Type: "string", Description: "同空间内的父节点 ID，省略时使用根目录。"}
	readerIdentifier := "同空间内唯一，最多 80 字符。允许小写字母、数字、点和连字符，首尾须为字母或数字。"
	bodyPassword := APIDocsParameter{Name: "documentPassword", Location: "JSON", Type: "string", Description: "可在正文覆盖或追加时传入文档密码。非空值优先于 X-Document-Password。"}
	page := APIDocsParameter{Name: "page", Location: "查询", Type: "integer", Description: "页码，从 1 开始，默认 1。"}
	pageSize := APIDocsParameter{Name: "pageSize", Location: "查询", Type: "integer", Description: "每页条数，默认 20，最多 100。"}
	revisionPageSize := pageSize
	revisionPageSize.Description = "每页条数，默认 30，最多 100。"
	attachmentResult := "data 包含 attachmentId、fileName、mimeType、sizeBytes 和预览信息。"
	jsonBody := "-H 'Content-Type: application/json' \\\n  --data "

	return []APIDocsGroup{
		{
			ID: "discovery", Title: "查找和读取", Description: "获取空间、目录、文档和可用模板。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "list-spaces", Method: "GET", Path: "/api/v1/spaces", Title: "列出空间",
					Description: "分页列出密钥所属用户有权访问的空间。", Scope: "documents:read", Status: apiDocsOK,
					Params:   []APIDocsParameter{page, pageSize},
					Response: "data 包含 items 和 pagination。空间条目包含 id、name、visibility 和 updatedAt，分页包含 page、pageSize 和 total。",
					Example:  apiDocsCurl("GET", "/spaces?page=1&pageSize=20", ""),
				},
				{
					ID: "get-space-tree", Method: "GET", Path: "/api/v1/spaces/:spaceId/tree", Title: "读取空间目录",
					Description: "读取经过权限过滤的文件夹和文档树。", Scope: "documents:read", Status: apiDocsOK,
					Params:   []APIDocsParameter{spaceID},
					Response: "data 包含 space 和 items。节点包含 id、title、type、sort 和 children，文档节点还包含 documentId。",
					Example:  apiDocsCurl("GET", "/spaces/$SPACE_ID/tree", ""),
				},
				{
					ID: "search-documents", Method: "GET", Path: "/api/v1/documents/search", Title: "搜索文档",
					Description: "在可访问的空间内按关键词检索。搜索结果排除加锁文档。", Scope: "documents:read", Status: apiDocsOK,
					Params: []APIDocsParameter{
						{Name: "q", Location: "查询", Type: "string", Required: true, Description: "搜索关键词，去除首尾空白后为 1 至 200 个字符。"},
						page, pageSize,
					},
					Response: "data 包含 items 和 pagination。每条命中包含 docId、spaceId、spaceName、title、routeKey 和 updatedAt。",
					Example:  apiDocsCurl("GET", "/documents/search", "  --get --data-urlencode 'q=项目周报'"),
				},
				{
					ID: "get-document", Method: "GET", Path: "/api/v1/documents/:docId", Title: "读取文档",
					Description: "读取文档信息，按需获取正文。正文需要复制权限；加锁时还需验证文档密码。", Scope: "documents:read", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID,
						{Name: "includeContent", Location: "查询", Type: "boolean", Description: "默认 false。设为 true 时请求正文。暂无可用正文的文档返回 400。"},
						{Name: "X-Document-Password", Location: "请求头", Type: "string", Description: "请求加锁文档的正文时必填。元数据请求可直接查看 locked。"},
					},
					Response: "data 包含 docId、nodeId、spaceId、title、version、contentVersion、locked、canCopy 和 canExport 等。按需返回 contentMd 或已生成的 Office contentHtml。",
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID?includeContent=true", ""),
				},
				{
					ID: "list-templates", Method: "GET", Path: "/api/v1/document-templates", Title: "列出已启用模板",
					Description: "按场景或关键词筛选新建文档时可用的模板。", Scope: "documents:read", Status: apiDocsOK,
					Params: []APIDocsParameter{
						{Name: "sceneKey", Location: "查询", Type: "string", Description: "按模板场景筛选。"},
						{Name: "keyword", Location: "查询", Type: "string", Description: "筛选模板名称和说明，最多 64 个字符。"},
						page, pageSize,
					},
					Response: "data 包含 items 和 pagination。模板条目包含 templateId、name、description、sceneKey 和 defaultTitle 等。",
					Example:  apiDocsCurl("GET", "/document-templates?page=1&pageSize=20", ""),
				},
			},
		},
		{
			ID: "creation", Title: "新建和导入", Description: "新建文档或将已有文件导入空间。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "create-document", Method: "POST", Path: "/api/v1/spaces/:spaceId/documents", Title: "新建文档",
					Description: "新建 Markdown 文档。启用 ONLYOFFICE 时可创建空白 Word 和 Excel，此时同时需要 documents:files。", Scope: "documents:create", Status: apiDocsCreated,
					Params: []APIDocsParameter{
						spaceID, title, parent,
						{Name: "documentIdentifier", Location: "JSON", Type: "string", Description: readerIdentifier},
						{Name: "format", Location: "JSON", Type: "string", Description: "默认 markdown，可选 docx 和 xlsx。"},
						{Name: "templateId", Location: "JSON", Type: "string", Description: "可为 Markdown 文档选用已启用模板。"},
						{Name: "contentMd", Location: "JSON", Type: "string", Description: "Markdown 初始正文。传入时优先于模板正文。"},
					},
					Response: "data 包含 nodeId、docId 和 version。初始版本为 1。",
					Example:  apiDocsCurl("POST", "/spaces/$SPACE_ID/documents", "  "+jsonBody+`'{"title":"项目周报","contentMd":"# 项目周报"}'`),
				},
				{
					ID: "import-files", Method: "POST", Path: "/api/v1/spaces/:spaceId/imports", Title: "导入文件",
					Description: "从 multipart/form-data 导入文件或目录。每次最多 200 个文件，每个最多 32 MiB，请求体最多 160 MiB，ZIP 展开最多 128 MiB。", Scope: "documents:files", Status: apiDocsOK,
					Params: []APIDocsParameter{
						spaceID,
						{Name: "files", Location: "表单", Type: "file[]", Description: "上传文件，可重复。单文件也可使用 file。需要提供文件或有效的 folderManifest。"},
						{Name: "parentId", Location: "表单", Type: "string", Description: "目标父节点 ID，兼容 targetNodeId，省略时导入到空间根目录。"},
						{Name: "autoExtractTitle", Location: "表单", Type: "boolean", Description: "尝试从内容提取标题，默认 false。"},
						{Name: "folderManifest", Location: "表单", Type: "JSON string", Description: "目录导入清单。paths 对应 files 顺序，可选 directories。路径须包含同一个上传根目录。"},
					},
					Response: "data 包含 totalCount、successCount、failedCount、items、failureItems 和 createdNodes。导入可能部分成功，使用 createdNodes[].documentId 获取已创建文档 ID。",
					Example:  apiDocsCurl("POST", "/spaces/$SPACE_ID/imports", "  --form 'files=@./项目计划.pdf' \\\n  --form 'files=@./工作笔记.md'"),
				},
			},
		},
		{
			ID: "directory", Title: "目录管理", Description: "新建文件夹，调整节点位置、名称和阅读标识。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "create-folder", Method: "POST", Path: "/api/v1/spaces/:spaceId/folders", Title: "新建文件夹",
					Description: "在空间根目录或指定父节点下新建文件夹。", Scope: "documents:manage", Status: apiDocsCreated,
					Params:   []APIDocsParameter{spaceID, title, parent},
					Response: "data 包含 nodeId。",
					Example:  apiDocsCurl("POST", "/spaces/$SPACE_ID/folders", "  "+jsonBody+`'{"title":"项目资料"}'`),
				},
				{
					ID: "update-node", Method: "PATCH", Path: "/api/v1/nodes/:nodeId", Title: "更新节点",
					Description: "更新文件夹或文档节点，至少提供一项修改。", Scope: "documents:manage", Status: apiDocsOK,
					Params: []APIDocsParameter{
						nodeID,
						{Name: "title", Location: "JSON", Type: "string", Description: title.Description},
						{Name: "parentId", Location: "JSON", Type: "string | null", Description: "新的父节点 ID。null 或空字符串表示移动到根目录。"},
						{Name: "sort", Location: "JSON", Type: "integer", Description: "非负排序值。"},
					},
					Response: "data 为 {}。",
					Example:  apiDocsCurl("PATCH", "/nodes/$NODE_ID", "  "+jsonBody+`'{"title":"最新项目资料"}'`),
				},
				{
					ID: "move-node", Method: "POST", Path: "/api/v1/nodes/:nodeId/move", Title: "移动或排序节点",
					Description: "把节点移动到指定父节点的同级位置。", Scope: "documents:manage", Status: apiDocsOK,
					Params: []APIDocsParameter{
						nodeID,
						{Name: "targetParentId", Location: "JSON", Type: "string | null", Description: "目标父节点 ID，省略或传 null 时移动到根目录。"},
						{Name: "targetIndex", Location: "JSON", Type: "integer", Required: true, Description: "从 0 开始的目标同级索引。"},
					},
					Response: "data 为 {}。",
					Example:  apiDocsCurl("POST", "/nodes/$NODE_ID/move", "  "+jsonBody+`'{"targetParentId":null,"targetIndex":0}'`),
				},
				{
					ID: "delete-node", Method: "DELETE", Path: "/api/v1/nodes/:nodeId", Title: "删除节点",
					Description: "删除单篇文档或空文件夹。删除含子节点的目录须显式启用递归，子树有加锁文档时会中止。", Scope: "documents:manage", Status: apiDocsOK,
					Params: []APIDocsParameter{
						nodeID,
						{Name: "recursive", Location: "查询", Type: "boolean", Description: "默认 false。设为 true 时递归删除子节点。"},
						{Name: "X-Document-Password", Location: "请求头", Type: "string", Description: "单独删除加锁文档时必填。"},
					},
					Response: "data 为 {}。未启用递归且存在子节点时返回 409。",
					Example:  apiDocsCurl("DELETE", "/nodes/$NODE_ID", ""),
				},
				{
					ID: "update-identifier", Method: "PATCH", Path: "/api/v1/documents/:docId/identifier", Title: "更新阅读标识",
					Description: "修改文档阅读链接使用的标识。", Scope: "documents:manage", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID,
						{Name: "identifier", Location: "JSON", Type: "string | null", Required: true, Description: readerIdentifier + "null 或空字符串表示恢复系统标识。"},
						password,
					},
					Response: "data 包含 documentId、readerUrl 和可选的 identifier。",
					Example:  apiDocsCurl("PATCH", "/documents/$DOC_ID/identifier", "  "+jsonBody+`'{"identifier":"project-notes"}'`),
				},
			},
		},
		{
			ID: "content", Title: "正文和源文件", Description: "覆盖或追加文本正文，替换及下载原文件。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "replace-document-content", Method: "PUT", Path: "/api/v1/documents/:docId", Title: "覆盖正文",
					Description: "用新内容覆盖 Markdown 或纯文本文档正文，生成一个新修订。", Scope: "documents:update", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID, baseVersion,
						{Name: "contentMd", Location: "JSON", Type: "string", Required: true, Description: "完整的新正文。传空字符串时清空正文。"},
						password, bodyPassword,
					},
					Response: apiDocsTextResult,
					Example:  apiDocsCurl("PUT", "/documents/$DOC_ID", "  "+jsonBody+`'{"baseVersion":1,"contentMd":"# 计划\n完成第一项任务。"}'`),
				},
				{
					ID: "append-document-content", Method: "POST", Path: "/api/v1/documents/:docId/append", Title: "追加正文",
					Description: "将新内容原样接到 Markdown 或纯文本文档末尾，生成一个新修订。", Scope: "documents:update", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID, baseVersion,
						{Name: "contentMd", Location: "JSON", Type: "string", Required: true, Description: `待追加的非空文本。需要换行时在文本开头包含 \n 或 \n\n。`},
						password, bodyPassword,
					},
					Response: apiDocsTextResult,
					Example:  apiDocsCurl("POST", "/documents/$DOC_ID/append", "  "+jsonBody+`'{"baseVersion":2,"contentMd":"\n\n已同步给团队。"}'`),
				},
				{
					ID: "replace-document-source", Method: "PUT", Path: "/api/v1/documents/:docId/source", Title: "替换源文件",
					Description: "上传同格式文件并生成一个新修订。适用于 Word、Excel、PDF 及保留原件的 PPT、图片和其他文件。", Scope: "documents:files", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID, multipartVersion,
						{Name: "file", Location: "表单", Type: "file", Required: true, Description: "待替换的源文件。最多 32 MiB，原生文档须保持格式，其他保留的原件须使用相同扩展名。"},
						password,
					},
					Response: apiDocsSourceResult,
					Example:  apiDocsCurl("PUT", "/documents/$DOC_ID/source", "  --form 'baseContentVersion=1' --form 'file=@./latest.docx'"),
				},
				{
					ID: "download-document", Method: "GET", Path: "/api/v1/documents/:docId/download", Title: "下载文档",
					Description: "需要文档的导出权限。下载当前的 Markdown、纯文本、Office 文件或保留的导入原件。", Scope: "documents:export", Status: apiDocsFileResponse,
					Params:   []APIDocsParameter{docID, password},
					Response: apiDocsDownload,
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/download", "  --dump-header ./download.headers --output ./download.response"),
				},
			},
		},
		{
			ID: "revisions", Title: "历史版本", Description: "查看、下载和恢复文档修订。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "list-revisions", Method: "GET", Path: "/api/v1/documents/:docId/revisions", Title: "列出修订",
					Description: "按版本倒序列出文本或源文件的修订。", Scope: "documents:read", Status: apiDocsOK,
					Params:   []APIDocsParameter{docID, page, revisionPageSize, password},
					Response: "data 包含 items、page 和 pageSize。修订条目包含 id、version、baseVersion、format、createdAt 和编辑者等信息。",
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/revisions?page=1&pageSize=30", ""),
				},
				{
					ID: "get-revision", Method: "GET", Path: "/api/v1/documents/:docId/revisions/:revisionId", Title: "读取修订",
					Description: "查询指定修订的元数据。正文需要文档的复制权限。", Scope: "documents:read", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID, revisionID,
						{Name: "includeContent", Location: "查询", Type: "boolean", Description: "默认 false。设为 true 时读取文本修订的正文。"},
						password,
					},
					Response: "data 为修订元数据，文件修订带有 file 元数据。符合权限条件的文本修订可返回 contentMd。",
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/revisions/$REVISION_ID?includeContent=true", ""),
				},
				{
					ID: "download-revision", Method: "GET", Path: "/api/v1/documents/:docId/revisions/:revisionId/download", Title: "下载修订",
					Description: "下载该修订的正文文件或源文件，需要文档的导出权限。", Scope: "documents:export", Status: apiDocsFileResponse,
					Params:   []APIDocsParameter{docID, revisionID, password},
					Response: apiDocsDownload,
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/revisions/$REVISION_ID/download", "  --dump-header ./revision.headers --output ./revision.response"),
				},
				{
					ID: "restore-text-revision", Method: "POST", Path: "/api/v1/documents/:docId/revisions/:revisionId/restore", Title: "恢复正文修订",
					Description: "从所选 Markdown 或纯文本修订恢复正文，生成一个新修订。", Scope: "documents:update", Status: apiDocsOK,
					Params:   []APIDocsParameter{docID, revisionID, baseVersion, password},
					Response: apiDocsTextResult,
					Example:  apiDocsCurl("POST", "/documents/$DOC_ID/revisions/$REVISION_ID/restore", "  "+jsonBody+`'{"baseVersion":3}'`),
				},
				{
					ID: "restore-source-revision", Method: "POST", Path: "/api/v1/documents/:docId/revisions/:revisionId/restore-source", Title: "恢复源文件修订",
					Description: "从同一文档的所选文件修订恢复源文件，生成一个新修订。", Scope: "documents:files", Status: apiDocsOK,
					Params:   []APIDocsParameter{docID, revisionID, baseContentVersion, password},
					Response: apiDocsSourceResult,
					Example:  apiDocsCurl("POST", "/documents/$DOC_ID/revisions/$REVISION_ID/restore-source", "  "+jsonBody+`'{"baseContentVersion":3}'`),
				},
			},
		},
		{
			ID: "attachments", Title: "附件", Description: "查询、上传、下载或删除文档附件。",
			Endpoints: []APIDocsEndpoint{
				{
					ID: "list-attachments", Method: "GET", Path: "/api/v1/documents/:docId/attachments", Title: "列出附件",
					Description: "列出文档的可见附件。文档的导入原件使用文档下载接口。", Scope: "documents:read", Status: apiDocsOK,
					Params:   []APIDocsParameter{docID, password},
					Response: "data.items 中每项包含 attachmentId、fileName、mimeType、sizeBytes 和预览信息。",
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/attachments", ""),
				},
				{
					ID: "upload-attachment", Method: "POST", Path: "/api/v1/documents/:docId/attachments", Title: "上传附件",
					Description: "上传一个附件并关联到指定文档，需要文档的编辑权限。", Scope: "documents:files", Status: apiDocsOK,
					Params: []APIDocsParameter{
						docID,
						{Name: "file", Location: "表单", Type: "file", Required: true, Description: "待上传的非空文件，最多 100 MiB。"},
						password,
					},
					Response: attachmentResult,
					Example:  apiDocsCurl("POST", "/documents/$DOC_ID/attachments", "  --form 'file=@./项目资料.pdf'"),
				},
				{
					ID: "delete-attachment", Method: "DELETE", Path: "/api/v1/documents/:docId/attachments/:attachmentId", Title: "删除附件",
					Description: "逻辑删除指定文档的附件，需要文档的编辑权限。", Scope: "documents:files", Status: apiDocsOK,
					Params:   []APIDocsParameter{docID, attachmentID, password},
					Response: "data 为 {}。",
					Example:  apiDocsCurl("DELETE", "/documents/$DOC_ID/attachments/$ATTACHMENT_ID", ""),
				},
				{
					ID: "download-attachment", Method: "GET", Path: "/api/v1/documents/:docId/attachments/:attachmentId/download", Title: "下载附件",
					Description: "下载指定附件，需要文档的导出权限。", Scope: "documents:export", Status: apiDocsFileResponse,
					Params:   []APIDocsParameter{docID, attachmentID, password},
					Response: apiDocsDownload,
					Example:  apiDocsCurl("GET", "/documents/$DOC_ID/attachments/$ATTACHMENT_ID/download", "  --dump-header ./attachment.headers --output ./attachment.response"),
				},
			},
		},
	}
}

func apiDocsCurl(method, path, options string) string {
	example := "curl --fail-with-body --silent --show-error"
	if method != "GET" {
		example += " --request " + method
	}
	example += " \"$API" + path + "\" \\\n  -H \"Authorization: Bearer $BUGODOC_API_KEY\""
	if options != "" {
		example += " \\\n" + options
	}
	return example
}
