package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

const (
	cookieName = "refresh_token"
	cookiePath = "/api/v1/auth"
	loginLimit = 10 // attempts per IP per minute
)

type Handler struct {
	svc    *Service
	rdb    *redis.Client
	secure bool
}

func NewHandler(svc *Service, rdb *redis.Client, secureCookie bool) *Handler {
	return &Handler{svc, rdb, secureCookie}
}

func (h *Handler) Register(g httpapi.Groups) {
	g.Public.POST("/auth/login", h.login)
	g.Public.POST("/auth/refresh", h.refresh)
	g.Editor.POST("/auth/logout", h.logout)
}

func (h *Handler) login(c *gin.Context) {
	var in struct {
		Email    string `json:"email" binding:"required,max=320"`
		Password string `json:"password" binding:"required,max=200"`
	}
	if err := httpapi.Allow(c, h.rdb, "rate:login:"+c.ClientIP(), loginLimit); err != nil {
		httpapi.Fail(c, err)
		return
	}
	if !httpapi.Bind(c, &in) {
		return
	}
	s, err := h.svc.Login(c, in.Email, in.Password)
	h.respond(c, s, err)
}

func (h *Handler) refresh(c *gin.Context) {
	token, err := c.Cookie(cookieName)
	if err != nil {
		httpapi.Fail(c, httpapi.Unauthorized("Please log in."))
		return
	}
	s, err := h.svc.Refresh(c, token)
	h.respond(c, s, err)
}

func (h *Handler) respond(c *gin.Context, s Session, err error) {
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	h.setCookie(c, s.refreshToken, int(RefreshTTL.Seconds()))
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, s)
}

func (h *Handler) logout(c *gin.Context) {
	if token, err := c.Cookie(cookieName); err == nil {
		if err := h.svc.Logout(c, token); err != nil {
			httpapi.Fail(c, err)
			return
		}
	}
	h.setCookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

func (h *Handler) setCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: value, Path: cookiePath, MaxAge: maxAge,
		HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteStrictMode})
}
