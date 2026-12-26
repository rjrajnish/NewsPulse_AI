package draft

import (
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc} }

func (h *Handler) Register(g httpapi.Groups) {
	g.Editor.POST("/stories/:id/drafts", h.generate)
	g.Editor.GET("/stories/:id/drafts", h.list)
	g.Editor.GET("/drafts/:id", h.get)
	g.Editor.POST("/drafts/:id/versions", h.saveEdit)
	g.Editor.POST("/drafts/:id/fact-check", h.factCheck)
}

var langRE = regexp.MustCompile(`^[a-z]{2,3}$`)

func (h *Handler) generate(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	in := struct {
		Language string `json:"language"`
	}{Language: "en"}
	if c.Request.ContentLength != 0 && !httpapi.Bind(c, &in) {
		return
	}
	if !langRE.MatchString(in.Language) {
		httpapi.Fail(c, httpapi.BadRequest("The language must be a code such as en or hi."))
		return
	}
	d, err := h.svc.Generate(c, httpapi.CurrentUser(c).ID, id, in.Language)
	reply(c, http.StatusCreated, d, err)
}

func (h *Handler) list(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	rows, err := h.svc.List(c, httpapi.CurrentUser(c), id)
	reply(c, http.StatusOK, gin.H{"data": rows}, err)
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	d, err := h.svc.Get(c, httpapi.CurrentUser(c), id)
	reply(c, http.StatusOK, d, err)
}

func (h *Handler) saveEdit(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	var in Content
	if !httpapi.Bind(c, &in) {
		return
	}
	d, err := h.svc.SaveEdit(c, httpapi.CurrentUser(c), id, in)
	reply(c, http.StatusCreated, d, err)
}

func (h *Handler) factCheck(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	d, err := h.svc.Check(c, httpapi.CurrentUser(c), id)
	reply(c, http.StatusOK, d, err)
}

func reply(c *gin.Context, status int, body any, err error) {
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(status, body)
}
