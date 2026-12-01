package response

import "net/http"

var (
	DocumentAPIKeyErrName = ErrorTemplate{
		Status: http.StatusBadRequest, Code: CodeInvalidName, Message: "请输入 1 至 64 个字符的密钥名称",
	}
	DocumentAPIKeyErrScopes = ErrorTemplate{
		Status: http.StatusBadRequest, Code: CodeInvalidRequest, Message: "请选择要授予密钥的文档权限",
	}
	DocumentAPIKeyErrNotFound = ErrorTemplate{
		Status: http.StatusNotFound, Code: CodeDocumentAPIKeyNotFound, Message: "API Key 不存在",
	}
)
