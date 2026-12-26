package source

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc} }

func (h *Handler) Register(g httpapi.Groups) {
	g.Admin.GET("/sources", h.list)
	g.Admin.POST("/sources", h.create)
	g.Admin.PATCH("/sources/:id", h.update)
}

func (h *Handler) list(c *gin.Context) {
	rows, err := h.svc.List(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

func (h *Handler) create(c *gin.Context) {
	var in Input
	if !httpapi.Bind(c, &in) {
		return
	}
	src, err := h.svc.Create(c, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, src)
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	var in Input
	if !httpapi.Bind(c, &in) {
		return
	}
	src, err := h.svc.Update(c, id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, src)
}
