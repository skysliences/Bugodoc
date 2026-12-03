package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/middleware"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
)

type adminBackupHandler struct {
	backup *service.AdminBackupService
}

func NewAdminBackupHandler(backup *service.AdminBackupService) *adminBackupHandler {
	return &adminBackupHandler{backup: backup}
}

func (h *adminBackupHandler) Get(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminErrAdminActorMissing.Write(c)
		return
	}
	settings, err := h.backup.GetSettings(c.Request.Context(), actor)
	if err != nil {
		setRequestErrmsg(c, err, "读取全量备份设置失败")
		response.FromError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, settings)
}

func (h *adminBackupHandler) Update(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminErrAdminActorMissing.Write(c)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32*1024)
	var input service.UpdateBackupSettingsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		setRequestErrmsg(c, err, "解析全量备份设置失败")
		response.AdminSystemConfigErrRequestBody.Write(c)
		return
	}
	settings, err := h.backup.UpdateSettings(c.Request.Context(), actor, response.RequestIDFromContext(c), input)
	if err != nil {
		setRequestErrmsg(c, err, "保存全量备份设置失败")
		response.FromError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, settings)
}

func (h *adminBackupHandler) Run(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminErrAdminActorMissing.Write(c)
		return
	}
	settings, err := h.backup.RunBackup(c.Request.Context(), actor, response.RequestIDFromContext(c))
	if err != nil {
		setRequestErrmsg(c, err, "启动全量备份失败")
		response.FromError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, settings)
}
