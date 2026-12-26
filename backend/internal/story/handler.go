package story

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc} }

func (h *Handler) Register(g httpapi.Groups) {
	g.Editor.GET("/stories", h.list)
	g.Editor.GET("/stories/:id", h.get)
	g.Editor.GET("/alerts", h.alerts)
}

func (h *Handler) list(c *gin.Context) {
	limit, err := strconv.ParseInt(c.DefaultQuery("limit", "20"), 10, 32)
	if err != nil || limit < 1 || limit > 100 {
		httpapi.Fail(c, httpapi.BadRequest("The limit must be 1 to 100."))
		return
	}
	page, err := h.svc.List(c, c.DefaultQuery("sort", "trending"), c.Query("language"), c.Query("cursor"), int32(limit))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	d, err := h.svc.Get(c, id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *Handler) alerts(c *gin.Context) {
	var after *int64
	if s := c.Query("after_id"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id < 0 {
			httpapi.Fail(c, httpapi.BadRequest("The after_id must be a number."))
			return
		}
		after = &id
	}
	rows, err := h.svc.Alerts(c, after)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}
