package admin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc} }

func (h *Handler) Register(g httpapi.Groups) {
	g.Admin.GET("/users", h.users)
	g.Admin.POST("/users", h.createUser)
	g.Admin.PATCH("/users/:id", h.updateUser)
	g.Admin.GET("/usage", h.usage)
}

func (h *Handler) users(c *gin.Context) {
	rows, err := h.svc.Users(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

func (h *Handler) createUser(c *gin.Context) {
	var in NewUser
	if !httpapi.Bind(c, &in) {
		return
	}
	u, err := h.svc.CreateUser(c, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

func (h *Handler) updateUser(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	var in UserPatch
	if !httpapi.Bind(c, &in) {
		return
	}
	u, err := h.svc.UpdateUser(c, httpapi.CurrentUser(c).ID, id, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

func (h *Handler) usage(c *gin.Context) {
	now := time.Now().UTC()
	from, to, err := httpapi.DateRange(c.Query("from"), c.Query("to"), now.AddDate(0, 0, -30))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	rows, err := h.svc.Usage(c, from, to)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}
