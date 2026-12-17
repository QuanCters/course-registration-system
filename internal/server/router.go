package server

import (
	"log/slog"
	"net/http"

	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/modules/iam"
	"course-registration-system/internal/modules/registration"
	"course-registration-system/internal/modules/scheduling"

	"github.com/gin-gonic/gin"
)

// RouterDeps groups the dependencies required to construct the API router.
type RouterDeps struct {
	Logger              *slog.Logger
	LoginRateLimitRPS   float64
	LoginRateLimitBurst int
	Health              *handler.HealthHandler
	IAM                 *iam.Handler
	Scheduling          *scheduling.Handler
	Registration        *registration.Handler
}

// NewRouter constructs the Gin engine with observability, security limits, healthchecks, and /api/v1 routes.
func NewRouter(deps RouterDeps) *gin.Engine {
	router := gin.New()
	router.Use(middleware.RequestID(), middleware.Logger(deps.Logger), middleware.Recovery())

	// Trust the direct peer only until a reverse proxy is configured explicitly.
	router.SetTrustedProxies(nil)
	router.HandleMethodNotAllowed = true

	router.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, httpx.ErrorResponse{
			Code:  "route_not_found",
			Error: "route not found",
		})
	})
	router.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, httpx.ErrorResponse{
			Code:  "method_not_allowed",
			Error: "method not allowed",
		})
	})

	healthHandler := deps.Health
	if healthHandler == nil {
		healthHandler = handler.NewHealthHandler()
	}
	router.GET("/health", healthHandler.Health)

	api := router.Group("/api/v1")
	api.GET("/health", healthHandler.Health)
	api.Use(middleware.MaxBodySize(httpx.MaxJSONBodyBytes))

	api.POST("/login", middleware.LoginRateLimit(deps.LoginRateLimitRPS, deps.LoginRateLimitBurst), deps.IAM.Login)

	authed := api.Group("", middleware.BearerAuth())
	authed.POST("/logout", deps.IAM.Logout)
	authed.PUT("/admin/users/:id/roles/:role", deps.IAM.SetRole)
	authed.GET("/offerings/:id/sections", deps.Scheduling.ListOfferingSections)
	authed.POST("/registrations", deps.Registration.RequestSection)
	authed.POST("/registrations/cancel", deps.Registration.CancelEnrollment)
	authed.GET("/enrollments", deps.Registration.ListMyEnrollments)
	authed.GET("/registrar/underfilled-sections", deps.Registration.ListUnderfilledSections)
	authed.GET("/registrar/corequisite-reviews", deps.Registration.ListCorequisiteReviews)
	authed.POST("/registrar/cancel-section", deps.Registration.CancelUnderfilledSection)

	return router
}
