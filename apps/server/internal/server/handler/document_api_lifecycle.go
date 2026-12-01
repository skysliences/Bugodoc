package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
)

func (h *documentAPIHandler) CreateFolder(c *gin.Context) {
	actorID := documentAPIActorID(c)
	spaceID, spaceAccess := h.workspace.requireNodeCreateAccess(c, actorID)
	if spaceAccess == nil {
		return
	}

	var req struct {
		Title    string  `json:"title"`
		ParentID *string `json:"parentId"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	if !validDocumentAPINodeTitle(req.Title) {
		response.WorkspaceErrCreateNodeRequest.Write(c)
		return
	}
	created := h.workspace.createNode(c, actorID, spaceID, spaceAccess, createWorkspaceNodeRequest{
		Title: req.Title, ParentID: req.ParentID, Type: models.NodeTypeFolder,
	})
	if created != nil {
		response.JSONWithStatus(c, http.StatusCreated, created)
	}
}

func (h *documentAPIHandler) UpdateNode(c *gin.Context) {
	nodeID := strings.TrimSpace(c.Param("nodeId"))
	var input struct {
		Title    *string         `json:"title"`
		ParentID json.RawMessage `json:"parentId"`
		Sort     *int            `json:"sort"`
	}
	if !readDocumentAPIJSON(c, &input) {
		return
	}
	if input.Title != nil && !validDocumentAPINodeTitle(*input.Title) ||
		input.Sort != nil && *input.Sort < 0 ||
		input.Title == nil && input.ParentID == nil && input.Sort == nil {
		response.WorkspaceErrUpdateNodeRequest.Write(c)
		return
	}
	request := updateWorkspaceNodeRequest{Title: input.Title, Sort: input.Sort}
	if input.ParentID != nil {
		var parentID string // A JSON null explicitly moves the node to the root.
		if err := json.Unmarshal(input.ParentID, &parentID); err != nil {
			response.WorkspaceErrUpdateNodeRequest.Write(c)
			return
		}
		request.ParentID = &parentID
	}
	h.workspace.updateNode(c, documentAPIActorID(c), nodeID, request)
}

func (h *documentAPIHandler) MoveNode(c *gin.Context) {
	var request moveWorkspaceNodeRequest
	if !readDocumentAPIJSON(c, &request) {
		return
	}
	h.workspace.moveNode(c, documentAPIActorID(c), strings.TrimSpace(c.Param("nodeId")), request)
}

func (h *documentAPIHandler) DeleteNode(c *gin.Context) {
	recursive, supplied := c.GetQuery("recursive")
	if supplied && recursive != "true" && recursive != "false" {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "recursive 须为 true 或 false")
		return
	}
	h.workspace.deleteNode(c, documentAPIActorID(c), strings.TrimSpace(c.Param("nodeId")), false, &documentAPINodeDeleteOptions{
		handler: h, recursive: recursive == "true",
	})
}

func (h *documentAPIHandler) ImportFiles(c *gin.Context) {
	if !requireDocumentAPIMultipart(c) {
		return
	}
	h.workspace.ImportDocuments(c)
}

type documentAPINodeDeleteOptions struct {
	handler   *documentAPIHandler
	recursive bool
}

func (o *documentAPINodeDeleteOptions) policy(c *gin.Context, node *repository.WorkspaceNodeRecord) (repository.WorkspaceNodeDeletePolicy, bool) {
	policy := repository.WorkspaceNodeDeletePolicy{RequireNoChildren: !o.recursive}
	password := c.GetHeader("X-Document-Password")
	if o.recursive || node.Type != models.NodeTypeDoc || password == "" {
		return policy, true
	}
	rows, err := o.handler.workspace.workspaceRepo.ListTreeNodesBySpaceID(c.Request.Context(), node.SpaceID)
	if err != nil {
		response.InternalError(c)
		return policy, false
	}
	for _, row := range rows {
		if row.NodeID != node.NodeID || row.DocumentID == nil {
			continue
		}
		documentID := *row.DocumentID
		generation, err := o.handler.authorizeDocumentPassword(c, documentID, documentAPIActorID(c), password)
		if err != nil {
			writeDocumentPasswordError(c, err)
			return policy, false
		}
		policy.AuthorizedDocumentID = documentID
		policy.AuthorizedPasswordGeneration = generation
		break
	}
	return policy, true
}

func validDocumentAPINodeTitle(title string) bool {
	title = strings.TrimSpace(title)
	return title != "" && utf8.RuneCountInString(title) <= 255 && !strings.ContainsRune(title, '\x00')
}
