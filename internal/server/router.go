package server

import (
	"net/http"

	"course-registration-system/internal/handler"

	"github.com/gin-gonic/gin"
)

func NewRouter(db handler.DBPinger) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	// Trust the direct peer only until a reverse proxy is configured explicitly.
	router.SetTrustedProxies(nil)
	router.HandleMethodNotAllowed = true

	router.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{"error": "route not found"})
	})
	router.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, gin.H{"error": "method not allowed"})
	})

	healthHandler := handler.NewHealthHandler(db)
	router.GET("/health", healthHandler.Health)
	api := router.Group("/api/v1")
	api.GET("/health", healthHandler.Health)

	return router
}
