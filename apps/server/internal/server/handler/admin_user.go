package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/middleware"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

type adminUserHandler struct {
	adminUserService *service.AdminUserService
}

type adminUserResponse struct {
	UserID           string                `json:"userId"`
	Email            string                `json:"email"`
	Name             string                `json:"name"`
	Role             service.AdminUserRole `json:"role"`
	CanEditRole      bool                  `json:"canEditRole"`
	Status           models.EntityStatus   `json:"status"`
	BannedReason     string                `json:"bannedReason"`
	BannedAt         *time.Time            `json:"bannedAt"`
	DeletedAt        *time.Time            `json:"deletedAt"`
	CreatedAt        time.Time             `json:"createdAt"`
	UpdatedAt        time.Time             `json:"updatedAt"`
	LoginIPAddresses []string              `json:"loginIpAddresses"`
}

type adminUserListResponse struct {
	Items      []adminUserResponse        `json:"items"`
	Pagination adminUserPaginationPayload `json:"pagination"`
}

type adminUserPaginationPayload struct {
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
	Total    int64 `json:"total"`
}

type createAdminUserRequest struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type updateAdminUserStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type updateAdminUserRoleRequest struct {
	Role string `json:"role"`
}

type adminUserLoginIPAddressesRequest struct {
	IPAddresses []string `json:"ipAddresses"`
}

type adminUserLoginIPAddressesResponse struct {
	LoginIPAddresses []string `json:"loginIpAddresses"`
}

type sendAdminUserPasswordResetEmailRequest struct{}

// NewAdminUserHandler 创建后台用户管理处理器。
func NewAdminUserHandler(adminUserService *service.AdminUserService) *adminUserHandler {
	return &adminUserHandler{adminUserService: adminUserService}
}

// CreateUser 后台新增用户。
func (h *adminUserHandler) CreateUser(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	var req createAdminUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		setRequestErrmsg(c, err, "解析请求体失败")
		response.AdminUserErrRequestBody.Write(c)
		return
	}

	payload, err := h.adminUserService.CreateUser(c.Request.Context(), service.CreateAdminUserInput{
		ActorUserID: actorUserID,
		RequestID:   response.RequestIDFromContext(c),
		Email:       req.Email,
		Name:        req.Name,
		Password:    req.Password,
		Role:        service.AdminUserRole(strings.ToLower(strings.TrimSpace(req.Role))),
	})
	if err != nil {
		setRequestErrmsg(c, err, "创建用户失败")
		response.FromError(c, err)
		return
	}

	response.JSON(c, http.StatusCreated, mapAdminUserResponse(payload))
}

// ListUsers 返回后台用户列表，支持关键词、状态、分页查询。
func (h *adminUserHandler) ListUsers(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	page, err := parseQueryInt(c.Query("page"))
	if err != nil {
		setRequestErrmsg(c, err, "解析页码失败")
		response.AdminUserErrPagePositiveInteger.Write(c)
		return
	}
	pageSize, err := parseQueryInt(c.Query("pageSize"))
	if err != nil {
		setRequestErrmsg(c, err, "解析每页条数失败")
		response.AdminUserErrPageSizePositiveInteger.Write(c)
		return
	}

	payload, err := h.adminUserService.ListUsers(c.Request.Context(), service.ListAdminUsersInput{
		ActorUserID:  actorUserID,
		Keyword:      strings.TrimSpace(c.Query("keyword")),
		StatusFilter: service.AdminUserStatusFilter(c.Query("status")),
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		setRequestErrmsg(c, err, "查询用户列表失败")
		response.FromError(c, err)
		return
	}

	items := make([]adminUserResponse, 0, len(payload.Items))
	for _, item := range payload.Items {
		items = append(items, mapAdminUserResponse(item))
	}

	response.JSON(c, http.StatusOK, adminUserListResponse{
		Items: items,
		Pagination: adminUserPaginationPayload{
			Page:     payload.Page,
			PageSize: payload.PageSize,
			Total:    payload.Total,
		},
	})
}

// UpdateStatus 更新后台目标用户状态（仅支持 active 与 banned）。
func (h *adminUserHandler) UpdateStatus(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	targetUserID := strings.TrimSpace(c.Param("userId"))
	if targetUserID == "" {
		setRequestErrmsg(c, nil, "用户 ID 不能为空")
		response.AdminUserErrUserIDRequired.Write(c)
		return
	}

	var req updateAdminUserStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		setRequestErrmsg(c, err, "解析请求体失败")
		response.AdminUserErrRequestBody.Write(c)
		return
	}

	payload, err := h.adminUserService.UpdateUserStatus(c.Request.Context(), service.UpdateAdminUserStatusInput{
		ActorUserID: actorUserID,
		RequestID:   response.RequestIDFromContext(c),
		UserID:      targetUserID,
		Status:      models.EntityStatus(strings.ToLower(strings.TrimSpace(req.Status))),
		Reason:      strings.TrimSpace(req.Reason),
	})
	if err != nil {
		response.FromError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, mapAdminUserResponse(payload))
}

// UpdateRole 更新后台目标用户角色（user/space_admin/platform_admin）。
func (h *adminUserHandler) UpdateRole(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	targetUserID := strings.TrimSpace(c.Param("userId"))
	if targetUserID == "" {
		setRequestErrmsg(c, nil, "用户 ID 不能为空")
		response.AdminUserErrUserIDRequired.Write(c)
		return
	}

	var req updateAdminUserRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		setRequestErrmsg(c, err, "解析请求体失败")
		response.AdminUserErrRequestBody.Write(c)
		return
	}

	payload, err := h.adminUserService.UpdateUserRole(c.Request.Context(), service.UpdateAdminUserRoleInput{
		ActorUserID: actorUserID,
		RequestID:   response.RequestIDFromContext(c),
		UserID:      targetUserID,
		Role:        service.AdminUserRole(strings.ToLower(strings.TrimSpace(req.Role))),
	})
	if err != nil {
		setRequestErrmsg(c, err, "更新用户角色失败")
		response.FromError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, mapAdminUserResponse(payload))
}

// UpdateLoginIPAddresses 设置目标用户的登录 IP。空数组解除限制。
func (h *adminUserHandler) UpdateLoginIPAddresses(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}
	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}
	var req adminUserLoginIPAddressesRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.IPAddresses == nil {
		response.AdminUserErrRequestBody.Write(c)
		return
	}
	addresses, err := h.adminUserService.UpdateLoginIPAddresses(c.Request.Context(), service.UpdateAdminUserLoginIPAddressesInput{
		ActorUserID: actorUserID,
		RequestID:   response.RequestIDFromContext(c),
		UserID:      c.Param("userId"),
		IPAddresses: req.IPAddresses,
	})
	if err != nil {
		setRequestErrmsg(c, err, "更新登录 IP 失败")
		response.FromError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, adminUserLoginIPAddressesResponse{LoginIPAddresses: addresses})
}

// ResetMFA 重置目标用户的二次验证绑定。
func (h *adminUserHandler) ResetMFA(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}
	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}
	var req struct{}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		response.AdminUserErrRequestBody.Write(c)
		return
	}
	if err := h.adminUserService.ResetMFA(c.Request.Context(), actorUserID, c.Param("userId"), response.RequestIDFromContext(c)); err != nil {
		setRequestErrmsg(c, err, "重置二次验证失败")
		response.FromError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, struct{}{})
}

// DeleteUser 软删除后台目标用户。
func (h *adminUserHandler) DeleteUser(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	targetUserID := strings.TrimSpace(c.Param("userId"))
	if targetUserID == "" {
		setRequestErrmsg(c, nil, "用户 ID 不能为空")
		response.AdminUserErrUserIDRequired.Write(c)
		return
	}

	if err := h.adminUserService.DeleteUser(
		c.Request.Context(),
		actorUserID,
		targetUserID,
		response.RequestIDFromContext(c),
	); err != nil {
		setRequestErrmsg(c, err, "删除用户失败")
		response.FromError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, struct{}{})
}

// SendPasswordResetEmail 发送后台目标用户密码重置邮件。
func (h *adminUserHandler) SendPasswordResetEmail(c *gin.Context) {
	if h == nil || h.adminUserService == nil {
		response.InternalError(c)
		return
	}

	actorUserID, err := middleware.AdminActorUserID(c)
	if err != nil {
		setRequestErrmsg(c, err, "解析管理员身份失败")
		response.AdminUserErrAdminActorMissing.Write(c)
		return
	}

	targetUserID := strings.TrimSpace(c.Param("userId"))
	if targetUserID == "" {
		setRequestErrmsg(c, nil, "用户 ID 不能为空")
		response.AdminUserErrUserIDRequired.Write(c)
		return
	}

	var req sendAdminUserPasswordResetEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		setRequestErrmsg(c, err, "解析请求体失败")
		response.AdminUserErrRequestBody.Write(c)
		return
	}

	result, err := h.adminUserService.SendPasswordResetEmail(c.Request.Context(), service.SendAdminUserPasswordResetEmailInput{
		ActorUserID:    actorUserID,
		RequestID:      response.RequestIDFromContext(c),
		UserID:         targetUserID,
		ClientIP:       strings.TrimSpace(c.ClientIP()),
		RequestBaseURL: requestBaseURL(c),
	})
	if err != nil {
		setRequestErrmsg(c, err, "发送密码重置邮件失败")
		response.FromError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, struct {
		Email     string `json:"email"`
		EmailSent bool   `json:"emailSent"`
		ResetURL  string `json:"resetUrl,omitempty"`
		ExpiresAt string `json:"expiresAt,omitempty"`
	}{
		Email:     result.Email,
		EmailSent: result.EmailSent,
		ResetURL:  result.ResetURL,
		ExpiresAt: formatResetLinkExpiry(result.ExpiresAt),
	})
}

// requestBaseURL 从当前请求还原站点访问地址（scheme://host）。
func requestBaseURL(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); forwarded != "" {
		if idx := strings.Index(forwarded, ","); idx >= 0 {
			forwarded = forwarded[:idx]
		}
		forwarded = strings.ToLower(strings.TrimSpace(forwarded))
		if forwarded == "http" || forwarded == "https" {
			scheme = forwarded
		}
	}
	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

func formatResetLinkExpiry(expiresAt time.Time) string {
	if expiresAt.IsZero() {
		return ""
	}
	return expiresAt.UTC().Format(time.RFC3339)
}

func parseQueryInt(rawValue string) (int, error) {
	trimmedValue := strings.TrimSpace(rawValue)
	if trimmedValue == "" {
		return 0, nil
	}
	parsedValue, err := strconv.Atoi(trimmedValue)
	if err != nil || parsedValue <= 0 {
		return 0, errors.New("invalid positive integer")
	}
	return parsedValue, nil
}

func mapAdminUserResponse(value service.AdminUserRecord) adminUserResponse {
	return adminUserResponse{
		UserID:           value.UserID,
		Email:            value.Email,
		Name:             value.Name,
		Role:             value.Role,
		CanEditRole:      value.CanEditRole,
		Status:           value.Status,
		BannedReason:     value.BannedReason,
		BannedAt:         value.BannedAt,
		DeletedAt:        value.DeletedAt,
		CreatedAt:        value.CreatedAt,
		UpdatedAt:        value.UpdatedAt,
		LoginIPAddresses: value.LoginIPAddresses,
	}
}
